package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sylvinus/agent-vm/internal/cage"
	"github.com/sylvinus/agent-vm/internal/managedproxy"
)

func enableMockRunningVM(t *testing.T, s *Server) {
	t.Helper()
	instanceDir := filepath.Join(s.profile, "state", "lima", cage.InstanceName(s.profile, s.environmentDir()))
	if err := os.MkdirAll(instanceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"pid":%d}`, os.Getpid())
	if err := os.WriteFile(filepath.Join(instanceDir, "cage-running.json"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxDesktopValidationAndRoutes(t *testing.T) {
	s := testServer(t)

	// 未启动 VM 时，状态与操作接口均应返回 409。
	if w := request(s, "GET", "/api/linux-desktop", s.origin, "", true); w.Code != http.StatusConflict {
		t.Fatalf("GET /api/linux-desktop without VM: got %d, want 409", w.Code)
	}
	if w := request(s, "POST", "/api/linux-desktop/start", s.origin, "{}", true); w.Code != http.StatusConflict {
		t.Fatalf("POST /api/linux-desktop/start without VM: got %d, want 409", w.Code)
	}
	if w := request(s, "GET", "/api/linux-desktop/apps", s.origin, "", true); w.Code != http.StatusConflict {
		t.Fatalf("GET /api/linux-desktop/apps without VM: got %d, want 409", w.Code)
	}

	// 写入存活进程 PID 模拟环境运行中，校验参数边界与非法请求拦截。
	enableMockRunningVM(t, s)

	if w := request(s, "POST", "/api/linux-desktop/unknown", s.origin, "{}", true); w.Code != http.StatusNotFound {
		t.Fatalf("unknown action: got %d, want 404", w.Code)
	}
	if w := request(s, "POST", "/api/linux-desktop/resize", s.origin, `{"width":100,"height":100,"scale":1}`, true); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid resize dimensions: got %d, want 400", w.Code)
	}

	// 校验非法软件包名、非法安装源与非法 desktop_id 均被 400 拒绝。
	badInstalls := []string{
		`{"kind":"apt","packages":[]}`,
		`{"kind":"apt","packages":["vim;rm -rf /"]}`,
		`{"kind":"deb","source":"http://insecure.example/a.deb"}`,
		`{"kind":"deb","source":"/tmp/../etc/passwd"}`,
		`{"kind":"appimage","name":"Bad Name!","source":"https://example.com/app.AppImage"}`,
		`{"kind":"unknown"}`,
	}
	for _, body := range badInstalls {
		if w := request(s, "POST", "/api/linux-desktop/apps/install", s.origin, body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("bad install %s: got %d, want 400", body, w.Code)
		}
	}

	badLaunches := []string{
		`{"desktop_id":""}`,
		`{"desktop_id":"../../etc/passwd.desktop"}`,
		`{"desktop_id":"bad;cmd.desktop"}`,
		`{"desktop_id":"not-desktop"}`,
	}
	for _, body := range badLaunches {
		if w := request(s, "POST", "/api/linux-desktop/apps/launch", s.origin, body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("bad launch %s: got %d, want 400", body, w.Code)
		}
	}

	badUninstalls := []string{
		`{"kind":"apt","target":"../bad"}`,
		`{"kind":"appimage","target":"../bad"}`,
		`{"kind":"deb","target":"foo"}`,
	}
	for _, body := range badUninstalls {
		if w := request(s, "POST", "/api/linux-desktop/apps/uninstall", s.origin, body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("bad uninstall %s: got %d, want 400", body, w.Code)
		}
	}
}

func TestLinuxDesktopResizeScriptAndValidators(t *testing.T) {
	script := linuxDesktopResizeScript(1440, 900)
	if !strings.Contains(script, "DISPLAY=:79") || !strings.Contains(script, "cage-1440x900") {
		t.Fatalf("unexpected resize script: %s", script)
	}
	if !validAptPackageName("firefox-esr") || !validAptPackageName("g++") || validAptPackageName("bad;pkg") {
		t.Fatal("validAptPackageName failed")
	}
	if !validInstallSource("https://example.com/a.deb") || !validInstallSource("/home/alex92/a.deb") {
		t.Fatal("validInstallSource rejected valid input")
	}
	if validInstallSource("http://example.com/a.deb") || validInstallSource("/tmp/../etc/a.deb") || validInstallSource("relative.deb") {
		t.Fatal("validInstallSource accepted unsafe input")
	}
}

func TestLinuxDesktopStartRequiresUnlockedAccount(t *testing.T) {
	s := testServer(t)
	s.account.lock()

	err := s.startLinuxDesktop()
	if err == nil || !strings.Contains(err.Error(), "请先登录 Cage") {
		t.Fatalf("locked account startLinuxDesktop() = %v, want login error without SSH", err)
	}

	s.account = nil
	err = s.startLinuxDesktop()
	if err == nil || !strings.Contains(err.Error(), "请先登录 Cage") {
		t.Fatalf("nil account startLinuxDesktop() = %v, want login error without SSH", err)
	}
}

func TestLinuxDesktopScriptKeyringAndSafety(t *testing.T) {
	required := []string{
		"gnome-keyring",
		"libglib2.0-bin",
		`mkfifo -m 0600 "$XDG_RUNTIME_DIR/unlock"`,
		`gnome-keyring-daemon --unlock --components=secrets < "$XDG_RUNTIME_DIR/unlock"`,
		"dbus-update-activation-environment DISPLAY XAUTHORITY HOME XDG_RUNTIME_DIR XDG_CURRENT_DESKTOP XDG_SESSION_TYPE",
		"/org/freedesktop/secrets/aliases/login",
		"/org/freedesktop/secrets/aliases/default",
		"org.freedesktop.Secret.Collection Locked",
		`touch "$XDG_RUNTIME_DIR/keyring-ready"`,
		"无法解锁客机密钥环，已有密钥数据未修改。",
		`timeout 5 sh -c 'cat >"$1/unlock"' sh "$runtime"`,
		`env["XDG_CURRENT_DESKTOP"] = "XFCE"`,
		`env["XDG_SESSION_TYPE"] = "x11"`,
		`NetworkNamespacePath=/run/netns/$ns`,
		`BindReadOnlyPaths=/etc/netns/$ns/resolv.conf:/etc/resolv.conf`,
		`InaccessiblePaths=-/run/systemd/resolve/io.systemd.Resolve -/run/dbus/system_bus_socket -/run/nscd/socket`,
		`-displayfd 3`,
		`sudo nsenter --mount="/proc/${main_pid}/ns/mnt"`,
		`shutil.rmtree(target)`,
	}
	for _, snippet := range required {
		if !strings.Contains(linuxDesktopScript, snippet) {
			t.Fatalf("linuxDesktopScript missing expected snippet %q", snippet)
		}
	}
	if strings.Contains(linuxDesktopScript, "rm -rf") {
		t.Fatal("linuxDesktopScript must not contain rm -rf")
	}
}

func TestLinuxDesktopStartCommandPassesKeyViaStdin(t *testing.T) {
	s := testServer(t)
	key := []byte("stub-desktop-keyring-unlock-secret")
	cmd := s.buildStartLinuxDesktopCmd(context.Background(), key)

	for _, arg := range cmd.Args {
		if strings.Contains(arg, string(key)) {
			t.Fatalf("secret key leaked into cmd.Args: %q", arg)
		}
	}
	for _, env := range cmd.Env {
		if strings.Contains(env, string(key)) {
			t.Fatalf("secret key leaked into cmd.Env: %q", env)
		}
	}
	remoteCmd := cmd.Args[len(cmd.Args)-1]
	if !strings.HasPrefix(remoteCmd, "exec /bin/bash -c ") || !strings.HasSuffix(remoteCmd, " -- start") {
		t.Fatalf("unexpected remote start command: %q", remoteCmd)
	}
	if !strings.Contains(remoteCmd, `linux_desktop_main "$@"`) {
		t.Fatalf("remote start command missing linux_desktop_main dispatch: %q", remoteCmd)
	}

	stdinBytes, err := io.ReadAll(cmd.Stdin)
	if err != nil {
		t.Fatalf("read cmd.Stdin: %v", err)
	}
	if !bytes.Equal(stdinBytes, key) {
		t.Fatalf("cmd.Stdin = %q, want %q", stdinBytes, key)
	}
}

func TestLinuxDesktopInstancesCRUDAndValidation(t *testing.T) {
	s := testServer(t)

	// 准备测试代理节点仓库（模拟远端 SOCKS5 节点）
	p := managedproxy.Store{
		Version: 1,
		Port:    17896,
		Auth:    managedproxy.Token(),
	}
	if err := p.Import("src", "", []byte(`proxies: [{name: 住宅节点, type: socks5, server: 203.0.113.10, port: 1080}]`), "src-1", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	nodeID := p.Sources[0].Nodes[0].ID

	// 空名或非法节点应返回 400
	if w := request(s, "POST", "/api/linux-desktop/instances", s.origin, `{"name":"   ","proxy_node_id":""}`, true); w.Code != http.StatusBadRequest {
		t.Fatalf("empty name: got %d, want 400", w.Code)
	}
	if w := request(s, "POST", "/api/linux-desktop/instances", s.origin, `{"name":"ops","proxy_node_id":"bad"}`, true); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid node: got %d, want 400", w.Code)
	}

	// 合法创建绑定住宅节点的隔离桌面
	w := request(s, "POST", "/api/linux-desktop/instances", s.origin, fmt.Sprintf(`{"name":"运维桌面","proxy_node_id":%q}`, nodeID), true)
	if w.Code != http.StatusOK {
		t.Fatalf("create instance: got %d (%s)", w.Code, w.Body.String())
	}
	var created linuxDesktopInstanceView
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !validClaudeID(created.ID) || created.Name != "运维桌面" || created.ProxyNodeID != nodeID || created.ProxyNodeName != "住宅节点" || !created.NodeAvailable {
		t.Fatalf("unexpected created instance: %+v", created)
	}

	// 查询列表在未启动 VM 时也应返回已配置实例
	w = request(s, "GET", "/api/linux-desktop/instances", s.origin, "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("list instances: got %d (%s)", w.Code, w.Body.String())
	}
	var listResp linuxDesktopInstancesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Instances) != 1 || listResp.Instances[0].ID != created.ID {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// 更新名称与切换为共享出口
	w = request(s, "PATCH", "/api/linux-desktop/instances/"+created.ID, s.origin, `{"name":"运维桌面-改","proxy_node_id":""}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("patch instance: got %d (%s)", w.Code, w.Body.String())
	}
	var updated linuxDesktopInstanceView
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Name != "运维桌面-改" || updated.ProxyNodeID != "" || !updated.NodeAvailable {
		t.Fatalf("unexpected updated instance: %+v", updated)
	}

	// 访问不存在实例或非法动作应返回 404
	if w := request(s, "POST", "/api/linux-desktop/instances/"+created.ID+"/invalid", s.origin, "{}", true); w.Code != http.StatusNotFound {
		t.Fatalf("invalid action: got %d, want 404", w.Code)
	}
	if w := request(s, "GET", "/api/linux-desktop/instances/not-an-id/vnc-credentials", s.origin, "", true); w.Code != http.StatusNotFound {
		t.Fatalf("invalid instance id: got %d, want 404", w.Code)
	}

	// 未启动 VM 时启动控制应返回 409
	if w := request(s, "POST", "/api/linux-desktop/instances/"+created.ID+"/start", s.origin, "{}", true); w.Code != http.StatusConflict {
		t.Fatalf("start without VM: got %d, want 409", w.Code)
	}

	// 删除实例（未运行 VM 时直接清理本地注册表）
	w = request(s, "DELETE", "/api/linux-desktop/instances/"+created.ID, s.origin, "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("delete instance: got %d (%s)", w.Code, w.Body.String())
	}
	awaitJobIdle(t, &s.jobs)

	w = request(s, "GET", "/api/linux-desktop/instances", s.origin, "", true)
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Instances) != 0 {
		t.Fatalf("expected 0 instances after delete, got %d", len(listResp.Instances))
	}
}

func TestLinuxDesktopInstanceStartCommandPassesEnvAndStdinKey(t *testing.T) {
	s := testServer(t)
	id := strings.Repeat("a", 24)
	key := []byte("isolated-desktop-unlock-secret")
	cmd := s.buildStartLinuxDesktopInstanceCmd(context.Background(), id, "node-"+id, "America/New_York", "en-US", key)

	remoteCmd := cmd.Args[len(cmd.Args)-1]
	if !strings.Contains(remoteCmd, "CAGE_DESKTOP_TZ=America/New_York") ||
		!strings.Contains(remoteCmd, "CAGE_DESKTOP_LANGUAGE=en-US") ||
		!strings.Contains(remoteCmd, "instance-start "+id+" node-"+id) {
		t.Fatalf("unexpected isolated start command: %q", remoteCmd)
	}
	if strings.Contains(remoteCmd, string(key)) {
		t.Fatalf("secret leaked into remote command")
	}
	stdinBytes, err := io.ReadAll(cmd.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stdinBytes, key) {
		t.Fatalf("cmd.Stdin = %q, want %q", stdinBytes, key)
	}
}
