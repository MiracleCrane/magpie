package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Recover a rejected, fully replayable Codex user turn on the selected
// account. No request is replayed after a partial answer or a tool call.
func (s *Server) retryCodexFullTurnAfterOverflow(ctx context.Context, p provider.Provider, body []byte, in http.Header, rejected *http.Response) *http.Response {
	if rejected.StatusCode != http.StatusBadRequest || ctx.Err() != nil ||
		!fromCodex(in) || sessionOf(in) == "" ||
		requestCallKind(in, requestSessionMetadata(in, body)) != "" {
		return rejected
	}
	var turn map[string]json.RawMessage
	var items []json.RawMessage
	if json.Unmarshal(body, &turn) != nil ||
		getIn(body, "previous_response_id").Str != "" ||
		json.Unmarshal(turn["input"], &items) != nil || len(items) < 2 {
		return rejected
	}
	latest := items[len(items)-1]
	if !codexTurnUserItem(latest) {
		return rejected
	}

	const maxErrorBody = 64 << 10
	b, err := io.ReadAll(io.LimitReader(rejected.Body, maxErrorBody))
	rejected.Body = compactRefusalBody{io.MultiReader(bytes.NewReader(b), rejected.Body), rejected.Body}
	if err != nil || getIn(b, "error.code").Str != "context_length_exceeded" {
		return rejected
	}

	// Send only the old context for summarization. A native compact response
	// is the replacement prefix; the unmodified new user item goes after it.
	compact := map[string]json.RawMessage{"model": turn["model"]}
	if v := turn["instructions"]; len(v) != 0 {
		compact["instructions"] = v
	}
	compact["input"], _ = json.Marshal(items[:len(items)-1])
	payload, err := marshalJSON(compact)
	if err != nil {
		return rejected
	}
	if limit := provider.CodexWindow(p.Account.User, modelOf(body)); limit > 0 {
		if smaller, ok := planCodexCompact(payload, limit); ok {
			payload = smaller
		}
	}

	compactCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	ch := in.Clone()
	ch.Set("Accept", "text/event-stream")
	ch.Del(turnMetadataHeader)
	askCompact := func(b []byte) (*http.Response, error) {
		stream := withFields(withCompactionTrigger(b), map[string]any{"stream": true})
		return s.forwardOnce(compactCtx, p, provider.Responses, "/responses", stream, ch)
	}
	c, err := askCompact(payload)
	if err != nil {
		return rejected
	}
	if compactOverflowStatus(c.StatusCode) {
		if smaller, ok := retryNativeCompact(c, payload); ok {
			c, err = askCompact(smaller)
			if err != nil {
				return rejected
			}
		}
	}
	defer c.Body.Close()
	if c.StatusCode != http.StatusOK {
		return rejected
	}

	const maxCompactReply = 8 << 20
	reply, err := io.ReadAll(io.LimitReader(c.Body, maxCompactReply+1))
	if err != nil || len(reply) > maxCompactReply {
		return rejected
	}
	checkpoint, ok := sealedCodexTurnReply(reply, compactKept(payload))
	if !ok {
		return rejected
	}
	replay, ok := codexReplayWithCompactPrefix(turn, checkpoint, latest, len(body))
	if !ok || ctx.Err() != nil {
		return rejected
	}
	log.Printf("codex turn recovery: compacted full replay on selected account (%d to %d bytes)", len(body), len(replay))
	next, err := s.forwardOnce(ctx, p, provider.Responses, "/responses", replay, in)
	if err != nil {
		return rejected
	}
	rejected.Body.Close()
	return next
}

func codexTurnUserItem(item json.RawMessage) bool {
	typ := topGet(item, "type").String()
	return (typ == "" || typ == "message") &&
		topGet(item, "role").String() == "user" && topGet(item, "content").Exists()
}

func codexReplayWithCompactPrefix(turn map[string]json.RawMessage, reply, latest []byte, originalSize int) ([]byte, bool) {
	var out struct {
		Object string            `json:"object"`
		Output []json.RawMessage `json:"output"`
	}
	if json.Unmarshal(reply, &out) != nil || out.Object != "response.compaction" {
		return nil, false
	}
	seal := false
	for _, item := range out.Output {
		if slices.Contains(compactionKinds, topGet(item, "type").String()) &&
			topGet(item, "encrypted_content").String() != "" {
			seal = true
		} else if !codexTurnUserItem(item) {
			return nil, false
		}
	}
	if !seal {
		return nil, false
	}
	turn["input"], _ = json.Marshal(append(out.Output, json.RawMessage(latest)))
	next, err := marshalJSON(turn)
	return next, err == nil && len(next) < originalSize
}

// A successful compaction on the ChatGPT account is a completed Responses
// stream. Some completed events omit output; retain its sealed done items.
func sealedCodexTurnReply(reply []byte, users []json.RawMessage) ([]byte, bool) {
	var completed json.RawMessage
	var items []json.RawMessage
	failed := false
	err := readSSE(bytes.NewReader(reply), func(_, data string) error {
		d := []byte(data)
		switch topGet(d, "type").String() {
		case "response.incomplete", "response.failed", "error":
			failed = true
		case "response.output_item.done":
			if it := topGet(d, "item"); it.IsObject() {
				items = append(items, json.RawMessage(it.Raw))
			}
		case "response.completed":
			if it := topGet(d, "response"); it.IsObject() {
				completed = json.RawMessage(it.Raw)
			}
		}
		return nil
	})
	if err != nil || failed || len(completed) == 0 {
		return nil, false
	}
	if status := topGet(completed, "status").String(); status != "" && status != "completed" {
		return nil, false
	}
	if len(topGet(completed, "output").Array()) == 0 {
		completed = withFields(completed, map[string]any{"output": items})
	}
	for _, it := range topGet(completed, "output").Array() {
		switch kind := it.Get("type").Str; {
		case slices.Contains(compactionKinds, kind) && it.Get("encrypted_content").Str != "":
		case kind == "reasoning":
		default:
			// Not a pure compaction response; never reuse tool calls.
			return nil, false
		}
	}
	return compactionReply(completed, users)
}
