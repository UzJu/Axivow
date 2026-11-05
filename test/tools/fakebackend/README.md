# fakebackend

L2/L3 测试用的进程内 fake Backend。它在 bufconn 上实现
`AgentControlService.Connect` 双向流，按脚本响应 Agent 消息，用于验证事件上报、
ACK 与策略下发闭环，不依赖真实 Backend、数据库或认证。

## 用法

```go
s, err := fakebackend.Start(fakebackend.Script{
    PolicySnapshot: &agentv1.PolicySnapshot{
        PolicyVersion: "v1",
        Revision:      "v1",
        PolicyYaml:    []byte("apiVersion: axivow/v1\n"),
    },
})
if err != nil { ... }
defer s.Close()

conn, err := s.Dial()
client := agentv1.NewAgentControlServiceClient(conn)
stream, err := client.Connect(ctx)
// 之后按 Agent 真实协议发送 AgentMessage 即可。
```

## API

| 成员 | 说明 |
| --- | --- |
| `Start(Script) (*Server, error)` | 在 bufconn 上启动服务，立即返回。 |
| `(*Server).Addr() string` | bufconn 监听地址（`bufnet`），进程外不可达；测试请用 `Dial`。 |
| `(*Server).Dial() (*grpc.ClientConn, error)` | 建立指向 fake backend 的客户端连接，由调用方关闭。 |
| `(*Server).Close()` | 停止服务并关闭监听，可重复调用。 |
| `(*Server).Hellos() []*AgentHello` | 按到达顺序记录的全部 AgentHello。 |
| `(*Server).Events() []*RuntimeEventBatch` | 按到达顺序记录的全部事件批次（含被拒绝的批次）。 |
| `(*Server).AcksSent() int` | 已发送的成功 ACK 数量；拒绝帧不计入。 |

`Script` 字段：

- `Welcome`：收到 AgentHello 后发送；为 nil 时发送 `EndpointId="fake-endpoint"`
  的最小合法 Welcome。
- `PolicySnapshot`：在 Welcome 之后发送；为 nil 时不发送。
- `RejectAck`：非 nil 时对每个事件批次回 `AgentAck{Rejected: [...]}`，而不是成功 ACK。

## 行为约定

- 首帧 Hello 会被记录并回 Welcome（不校验安装身份、不要求 Bearer 令牌）。
- `RuntimeEventBatch` 一律记录；成功 ACK 按真实 Backend 语义填充
  `AcceptedEventIds` 与最高的 `AcknowledgedThroughSequence`。
- 其他帧（Heartbeat、Capabilities、AssetSnapshot、ActionResult、UpgradeResult）
  直接忽略，不阻塞流。
- 每个连接一个 goroutine，记录与计数由互斥锁保护；支持多连接并发。

## 未实现 / 边界

- **HTTP enroll 未实现**：`POST /api/v1/agent/enroll`（含 `X-Enrollment-Code`）
  不在本包范围内。测试客户端直接 `Dial`，无需注册或令牌。
- **无认证与首帧校验**：不验证 installation_id 与令牌绑定，也不拒绝非 Hello 首帧。
- **无 ControlCommand / UpgradeOffer 下发**：`Script` 目前只有 Welcome、
  PolicySnapshot、RejectAck 三个可编程点。后续可新增对应字段，在 Welcome 或 ACK
  之后发送，保持 `Start` 签名不变。
- **无持久化**：只保留内存中的消息记录，`Close` 后丢失。
- **拒绝帧载体**：proto 的 `BackendMessage` 没有顶层拒绝 oneof，拒绝项只能通过
  `AgentAck.Rejected` 承载，与真实 Backend 一致。
