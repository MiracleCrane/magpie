package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const sealDone = `{"type":"response.output_item.done","item":{"type":"compaction","encrypted_content":"mock-seal"}}`
const sealComplete = `{"type":"response.completed","response":{"id":"resp_compact","status":"completed","output":[]}}`

func TestCodexFullTurnOverflowRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, code, extra, compactReply string
		providerQuotaExhausted          bool
		wantPaths                       string
		wantStatus                      int
	}{
		{"active switch", "context_length_exceeded", "", "", false, "/responses,/responses:compact,/responses", 200},
		{"switch after quota", "context_length_exceeded", "", "", true, "/responses,/responses,/responses:compact,/responses", 200},
		{"delta not replayed", "context_length_exceeded", ",\"previous_response_id\":\"resp_old\"", "", false, "/responses", 400},
		{"other bad request", "unsupported_parameter", "", "", false, "/responses", 400},
		{"compaction failed", "context_length_exceeded", "", "{\"object\":\"response.compaction\",\"output\":[]}", false, "/responses,/responses:compact", 400},
		{"compaction request", "context_length_exceeded", "", "", false, "/responses", 400},
		{"replay still too large", "context_length_exceeded", "", "", false, "/responses,/responses:compact,/responses", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var paths, bodies, accounts []string
			codexUpstreamAt(t, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				s := string(b)
				path := strings.TrimPrefix(r.URL.Path, "/backend-api/codex")
				if strings.Contains(s, "compaction_trigger") {
					path += ":compact"
				}
				paths = append(paths, path)
				bodies = append(bodies, s)
				accounts = append(accounts, r.Header.Get("ChatGPT-Account-ID"))
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.Contains(s, "OLD-QUOTA-PROBE"):
					w.WriteHeader(http.StatusTooManyRequests)
					io.WriteString(w, "{\"error\":{\"code\":\"usage_limit_reached\"}}")
				case strings.Contains(s, "compaction_trigger"):
					w.Header().Set("Content-Type", "text/event-stream")
					if tc.compactReply != "" {
						io.WriteString(w, tc.compactReply)
					} else {
						io.WriteString(w, sse(
							"data: "+sealDone, "data: "+sealComplete))
					}
				case strings.Contains(s, "mock-seal") && tc.name != "replay still too large":
					io.WriteString(w, "{\"id\":\"resp_ok\",\"output\":[]}")
				default:
					w.WriteHeader(http.StatusBadRequest)
					io.WriteString(w, "{\"error\":{\"code\":\""+tc.code+"\"}}")
				}
			})
			p, _, ok := provider.Resolve("codex/gpt-6.1-sol")
			if !ok || p.Account == nil {
				t.Fatal("test Codex account not resolved")
			}
			in := http.Header{}
			in.Set("User-Agent", "codex_cli_rs/0.172.0")
			in.Set("Session_id", "switch-test")
			s := New()
			ctx := context.Background()
			if tc.providerQuotaExhausted {
				old, err := s.forwardOnce(ctx, p, provider.Responses, "/responses", []byte("{\"model\":\"gpt-6-astra\",\"input\":\"OLD-QUOTA-PROBE\"}"), in)
				if err != nil || old == nil || old.StatusCode != 429 {
					t.Fatalf("old quota response %v %v", old, err)
				}
				old.Body.Close()
			}
			if tc.name == "compaction request" {
				ctx = context.WithValue(ctx, codexCompactWireKey{}, true)
			}
			history := strings.Repeat("older reply ", 500)
			body := []byte("{\"model\":\"gpt-6.1-sol\",\"stream\":true,\"input\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":\"" + history + "\"},{\"type\":\"message\",\"role\":\"user\",\"content\":[{\"type\":\"input_text\",\"text\":\"NEW-MESSAGE\"},{\"type\":\"input_image\",\"image_url\":\"data:image/png;base64,AA==\"}]}],\"tools\":[{\"type\":\"function\",\"name\":\"test_tool\",\"parameters\":{\"type\":\"object\"}}]" + tc.extra + "}")
			got, err := s.forward(ctx, p, provider.Responses, "gpt-6.1-sol", "/responses", body, in)
			if err != nil {
				t.Fatal(err)
			}
			defer got.Body.Close()
			mu.Lock()
			defer mu.Unlock()
			if got.StatusCode != tc.wantStatus || strings.Join(paths, ",") != tc.wantPaths {
				t.Fatalf("status %d, paths %q; wanted %d %s", got.StatusCode, paths, tc.wantStatus, tc.wantPaths)
			}
			if tc.wantStatus == 200 {
				n := len(bodies)
				if strings.Contains(bodies[n-2], "NEW-MESSAGE") || strings.Contains(bodies[n-2], "test_tool") ||
					strings.Count(bodies[n-1], "NEW-MESSAGE") != 1 || !strings.Contains(bodies[n-1], "image/png") ||
					!strings.Contains(bodies[n-1], "test_tool") || strings.Contains(bodies[n-1], "older reply") ||
					accounts[n-1] == "" || accounts[n-1] != accounts[n-2] || accounts[n-1] != accounts[n-3] {
					t.Fatalf("compaction or replay did not preserve the new message and selected account")
				}
			}
		})
	}
}

func TestCodexDesktopRoutedFullTurnOverflow(t *testing.T) {
	var mu sync.Mutex
	var sequence []string
	codexUpstreamAt(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case compactionTriggerIn(b):
			sequence = append(sequence, "compact")
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse("data: "+sealDone, "data: "+sealComplete))
		case strings.Contains(string(b), "mock-seal"):
			sequence = append(sequence, "continued")
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(`data: {"type":"response.completed","response":{"id":"resp_restored","status":"completed","output":[]}}`))
		default:
			sequence = append(sequence, "rejected")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}`)
		}
	})
	body := `{"model":"codex/gpt-6.1-sol","stream":true,"tools":[{"type":"function","name":"shell","parameters":{"type":"object"}}],"input":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OLD-CONTEXT"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"ORIGINAL NEW QUESTION"}]}]}`
	req := httptest.NewRequest(http.MethodPost, CodexPath+"/responses", strings.NewReader(body))
	req.Header.Set("User-Agent", "Codex Desktop/26.1123.92249")
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Session_id", "routed-desktop-switch")
	w := httptest.NewRecorder()
	New().Handler().ServeHTTP(w, req)
	mu.Lock()
	defer mu.Unlock()
	if w.Code != 200 || strings.Join(sequence, ",") != "rejected,compact,continued" ||
		!strings.Contains(w.Body.String(), "resp_restored") {
		t.Fatalf("status %d, steps %v, response %.350s", w.Code, sequence, w.Body.String())
	}
}
