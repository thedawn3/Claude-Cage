# 安全问题

Cage 仍处于 Alpha。隔离与网络检查的范围见 [README](README.md) 和[网络与数据边界](docs/getting-started.md#网络与数据边界)。

请勿在公开 Issue 中上传代理订阅、节点密码、会话入口、访问令牌、完整配置目录或未脱敏的诊断输出。

- `third_party/gvisor-tap-vsock/test-win-sshproxy/mock_sshserver.go` 与 `third_party/sftp/server_integration_test.go` 中的测试私钥仅为 fixture，视作公开数据，不得用于真实账号、部署或授权。
- 仅使用你有权访问的账号、代理和主机。Cage 不改变服务商的账号规则；代理和网络检查也不是匿名、流量隔离或防泄漏保证。仅在受信网络开放工作台、远程接口和桌面访问，按需共享项目与本机能力。
- 再分发前核对 [NOTICE](NOTICE)、[THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES) 和组件自身条款；保留所需的署名与许可文本，并履行适用的源码提供义务。Cage 的 MIT 许可证不会替你授予分发第三方应用或二进制的权利。

如果发现可绕过隔离、读取未共享文件或访问控制接口的问题，请使用仓库的 **Security → Report a vulnerability** 私下报告。若该入口尚未启用，请先通过 [维护者的 GitHub 主页](https://github.com/Lee-xeo) 联系维护者，仅说明需要私下报告安全问题，不公开漏洞细节。

报告请包含Cage 版本、操作系统版本与处理器架构、最小复现步骤、预期边界和实际结果。用测试文件和占位凭据复现，并说明是否仍在影响真实数据。
