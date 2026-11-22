package workbench

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sylvinus/agent-vm/internal/cage"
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
		`timeout 5 sh -c 'cat >"$1/unlock"' sh /run/cage-linux-desktop`,
		`env["XDG_CURRENT_DESKTOP"] = "XFCE"`,
		`env["XDG_SESSION_TYPE"] = "x11"`,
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
