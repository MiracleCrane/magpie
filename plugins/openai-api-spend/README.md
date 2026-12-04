# OpenAI API 已花费 · Magpie 只读卡

在用量页显示 OpenAI 组织按 **UTC 自然月**累计的官方 API 费用。查询包括同组织直接发到 OpenAI 的请求（例如转写），不要求经过 Magpie。这里显示的是**已花费**，不是赠额余额、银行卡扣款或 Codex 周额度。

## 启用

1. 在 OpenAI Platform 选对 API 组织，在 [Admin API Keys](https://platform.openai.com/settings/organization/admin-keys) 创建一个专用组织 Admin Key。**不要贴到聊天、供应商配置或 Git**。
2. Windows 用当前登录用户运行这个目录的 `./store-openai-cost-key.ps1`，在隐藏提示中粘贴。仅存当前 Windows 用户的 DPAPI 加密文件，换电脑需重新保存。其他系统可以在启动 Magpie 的进程环境设置 `MAGPIE_OPENAI_COST_ADMIN_KEY`；该变量也可以覆盖 Windows 文件。
3. 在 Magpie「插件」的安装输入框填本目录的绝对路径，或 `magpie plugin add <本目录的绝对路径>`。在「从插件添加」里选择 **OpenAI API 已花费**，点 **启用只读卡片**。这一按钮不要求输入 Key。
4. 在「用量」看卡片。点 **立即查花费** 可绕过五分钟复用；若刷新失败，卡上会标明上次成功时间，不把失败显示成零。需要代理时，让这个插件供应商走你已经在用的 OpenAI 代理，不改全局代理。

该插件不提供推理模型，不参加额度判断或路由。插件账号只保存非敏感启用标记；本机密钥不进插件账户、供应商 Key、备份或 Git。只向官方 `GET https://api.openai.com/v1/organization/costs` 发送密钥，且不跟随重定向。卸载只读插件不改变现有供应商；停用后可自行删除本机加密文件并撤销专用 Admin Key。

测试：`node --test index.test.js`。
