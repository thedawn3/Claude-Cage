#!/usr/bin/env bash
# 在 Cage 客机（Debian 13）内管理原生 XFCE4 完整桌面及任意桌面应用的安装、卸载与启动。
set -euo pipefail

# 通过当前登录用户解析真实家目录，避免维护上下文或子环境覆盖引起路径偏差
cage_linux_desktop_home() {
  local user_name home_dir
  user_name="$(id -un)"
  home_dir="$(getent passwd "$user_name" | cut -d: -f6 || true)"
  if [[ -z "$home_dir" ]]; then
    home_dir="${HOME:-/home/$user_name}"
  fi
  printf '%s' "$home_dir"
}

# 解析可用于当前会话的 APT 缓存/网络配置并执行包管理命令
cage_linux_apt_update() {
  sudo env DEBIAN_FRONTEND=noninteractive APT_CONFIG="${CAGE_APT_CONFIG:-/dev/null}" \
    apt-get -o DPkg::Lock::Timeout=60 update </dev/null
}

cage_linux_apt_install() {
  sudo env DEBIAN_FRONTEND=noninteractive APT_CONFIG="${CAGE_APT_CONFIG:-/dev/null}" \
    apt-get -o DPkg::Lock::Timeout=60 install -y --no-install-recommends "$@" </dev/null
}

cage_linux_desktop_status() {
  python3 - <<'PY'
import json
import subprocess

def run(*args):
    return subprocess.run(args, capture_output=True, text=True).stdout.strip()

pkg = run("dpkg-query", "-W", "-f=${Status}\n${Version}", "xfce4-session").splitlines()
installed = bool(pkg and pkg[0] == "install ok installed")
version = pkg[1] if installed and len(pkg) > 1 else ""
state = run("systemctl", "is-active", "cage-linux-desktop.service")
result = run("systemctl", "show", "--property=Result", "--value", "cage-linux-desktop.service") if state == "failed" else ""
print(json.dumps({
    "installed": installed,
    "version": version,
    "running": state == "active",
    "failed": state == "failed",
    "display_scale": 1.0,
    "failure_reason": "oom-kill" if result == "oom-kill" else "",
}))
PY
}

cage_linux_desktop_install() {
  cage_linux_apt_update
  # 核心必装包：完整 XFCE4 桌面、终端、文件管理器、D-Bus、VNC 会话工具、桌面条目索引与密钥环工具
  local core_pkgs=(
    xfce4
    xfce4-terminal
    thunar
    dbus-x11
    x11-xserver-utils
    xdg-utils
    socat
    desktop-file-utils
    shared-mime-info
    adwaita-icon-theme
    tigervnc-standalone-server
    tigervnc-tools
    gnome-keyring
    libglib2.0-bin
  )
  # 增强扩展包：剪贴板守护、图形包管理器、AppImage FUSE 运行时、Flatpak、认证弹窗代理
  local extra_candidates=(
    xfce4-clipman-plugin
    lxpolkit
    policykit-1-gnome
    libfuse2t64
    libfuse2
    flatpak
    synaptic
  )
  local install_pkgs=("${core_pkgs[@]}")
  local pkg cand
  for pkg in "${extra_candidates[@]}"; do
    cand="$(apt-cache policy "$pkg" 2>/dev/null | awk '/Candidate:/ {print $2; exit}')"
    if [[ -n "$cand" && "$cand" != "(none)" ]]; then
      install_pkgs+=("$pkg")
    fi
  done
  cage_linux_apt_install "${install_pkgs[@]}"
  if ! command -v xfce4-session >/dev/null 2>&1; then
    echo "XFCE4 桌面核心组件安装未完成，请检查软件源后重试。" >&2
    return 1
  fi
  sudo update-desktop-database >/dev/null 2>&1 || true
}

cage_linux_desktop_start() {
  if ! command -v xfce4-session >/dev/null 2>&1; then
    echo "请先安装 Linux 桌面。" >&2
    return 1
  fi
  if systemctl is-active --quiet cage-linux-desktop.service; then
    if ! command -v gnome-keyring-daemon >/dev/null 2>&1 || [[ -f /run/cage-linux-desktop/keyring-ready ]]; then
      return 0
    fi
    # 旧版或未完成密钥环解锁的运行中会话需先停止，避免后续 systemd-run 单元名冲突
    sudo systemctl stop cage-linux-desktop.service 2>/dev/null || true
  fi
  sudo systemctl reset-failed cage-linux-desktop.service 2>/dev/null || true

  local user_name home_dir base_dir session_script
  user_name="$(id -un)"
  home_dir="$(cage_linux_desktop_home)"
  base_dir="$home_dir/.local/share/cage-linux-desktop"
  mkdir -p "$base_dir"
  chmod 0700 "$base_dir"
  session_script="$base_dir/session.sh"

  cat >"$session_script" <<'SESSION'
#!/usr/bin/env bash
set -euo pipefail
umask 077

export XDG_RUNTIME_DIR="/run/cage-linux-desktop"
export XAUTHORITY="$XDG_RUNTIME_DIR/Xauthority"
export DISPLAY=":79"
export XDG_CURRENT_DESKTOP="XFCE"
export XDG_SESSION_TYPE="x11"

mkdir -p "$XDG_RUNTIME_DIR" "$HOME/.config/xfce4/xfconf/xfce-perchannel-xml"
chmod 0700 "$XDG_RUNTIME_DIR"

# 仅在首次未配置时关闭 xfwm4 合成器，确保无硬件 GPU 加速下桌面拖拽流畅不卡顿
xfwm4_cfg="$HOME/.config/xfce4/xfconf/xfce-perchannel-xml/xfwm4.xml"
if [[ ! -f "$xfwm4_cfg" ]]; then
  cat >"$xfwm4_cfg" <<'XFWM4'
<?xml version="1.0" encoding="UTF-8"?>
<channel name="xfwm4" version="1.0">
  <property name="general" type="empty">
    <property name="use_compositing" type="bool" value="false"/>
  </property>
</channel>
XFWM4
fi

# 生成本次会话独立的 8 位随机 VNC 密码，不对外暴露明文端口
od -An -N4 -tx1 /dev/urandom | tr -d ' \n' > "$XDG_RUNTIME_DIR/password"
chmod 0600 "$XDG_RUNTIME_DIR/password"
tigervncpasswd -f < "$XDG_RUNTIME_DIR/password" > "$XDG_RUNTIME_DIR/vnc-password"
chmod 0600 "$XDG_RUNTIME_DIR/vnc-password"

rm -f "$XDG_RUNTIME_DIR/vnc.sock" "$XDG_RUNTIME_DIR/dbus-address" "$XDG_RUNTIME_DIR/unlock" "$XDG_RUNTIME_DIR/keyring-ready"
touch "$XAUTHORITY"
cookie="$(mcookie)"
xauth -f "$XAUTHORITY" add "$DISPLAY" . "$cookie"

Xtigervnc "$DISPLAY" \
  -geometry 1440x900 \
  -depth 24 \
  -rfbport -1 \
  -rfbunixpath "$XDG_RUNTIME_DIR/vnc.sock" \
  -rfbunixmode 0600 \
  -auth "$XAUTHORITY" \
  -nolisten tcp \
  -SecurityTypes VncAuth \
  -PasswordFile "$XDG_RUNTIME_DIR/vnc-password" \
  -AlwaysShared >/dev/null 2>&1 &
vnc_pid=$!

cleanup() {
  rm -f "$XDG_RUNTIME_DIR/unlock" 2>/dev/null || true
  kill -TERM "$vnc_pid" 2>/dev/null || true
}
trap cleanup EXIT TERM INT

for _ in $(seq 1 100); do
  if ! kill -0 "$vnc_pid" 2>/dev/null; then
    echo "Xtigervnc 进程提前退出" >&2
    exit 1
  fi
  if [[ -S "$XDG_RUNTIME_DIR/vnc.sock" ]]; then
    break
  fi
  sleep 0.1
done
test -S "$XDG_RUNTIME_DIR/vnc.sock"

# 禁用 X11 屏保与 DPMS 息屏，防止长时间挂机后画面黑屏
xset s off -dpms >/dev/null 2>&1 || true
printf '1\n' > "$XDG_RUNTIME_DIR/display-scale"

if command -v dbus-run-session >/dev/null 2>&1; then
  exec dbus-run-session -- /bin/bash -ec '
    set -euo pipefail
    umask 077
    cleanup_unlock() {
      rm -f "$XDG_RUNTIME_DIR/unlock" 2>/dev/null || true
    }
    trap cleanup_unlock EXIT TERM INT
    printf "%s\n" "${DBUS_SESSION_BUS_ADDRESS:-}" > "$XDG_RUNTIME_DIR/dbus-address"
    chmod 0600 "$XDG_RUNTIME_DIR/dbus-address" 2>/dev/null || true
    if command -v dbus-update-activation-environment >/dev/null 2>&1; then
      dbus-update-activation-environment DISPLAY XAUTHORITY HOME XDG_RUNTIME_DIR XDG_CURRENT_DESKTOP XDG_SESSION_TYPE
    fi
    if command -v gnome-keyring-daemon >/dev/null 2>&1; then
      rm -f "$XDG_RUNTIME_DIR/unlock" "$XDG_RUNTIME_DIR/keyring-ready"
      mkfifo -m 0600 "$XDG_RUNTIME_DIR/unlock"
      unlock_rc=0
      gnome-keyring-daemon --unlock --components=secrets < "$XDG_RUNTIME_DIR/unlock" >/dev/null || unlock_rc=$?
      rm -f "$XDG_RUNTIME_DIR/unlock"
      if [[ "$unlock_rc" -ne 0 ]]; then
        echo "无法解锁客机密钥环，已有密钥数据未修改。" >&2
        exit "$unlock_rc"
      fi
      keyring_unlocked() {
        gdbus call --session --dest org.freedesktop.secrets --object-path /org/freedesktop/secrets/aliases/login --method org.freedesktop.DBus.Properties.Get org.freedesktop.Secret.Collection Locked 2>/dev/null | grep -q false &&
        gdbus call --session --dest org.freedesktop.secrets --object-path /org/freedesktop/secrets/aliases/default --method org.freedesktop.DBus.Properties.Get org.freedesktop.Secret.Collection Locked 2>/dev/null | grep -q false
      }
      for _ in $(seq 1 60); do
        if keyring_unlocked; then
          break
        fi
        sleep 0.1
      done
      if ! keyring_unlocked; then
        # 解锁失败时绝不删除或重置已有 login.keyring，直接以非零状态退出
        echo "无法解锁客机密钥环，已有密钥数据未修改。" >&2
        exit 1
      fi
      touch "$XDG_RUNTIME_DIR/keyring-ready"
    fi
    trap - EXIT TERM INT
    exec startxfce4
  '
fi
if command -v gnome-keyring-daemon >/dev/null 2>&1; then
  echo "缺少 dbus-run-session，无法初始化桌面密钥环会话。" >&2
  exit 1
fi
exec startxfce4
SESSION
  chmod 0700 "$session_script"

  cage_linux_desktop_start_ok=0
  cleanup_linux_desktop_start() {
    if [[ "${cage_linux_desktop_start_ok:-0}" -ne 1 ]]; then
      sudo systemctl stop cage-linux-desktop.service 2>/dev/null || true
      sudo systemctl reset-failed cage-linux-desktop.service 2>/dev/null || true
    fi
  }
  trap cleanup_linux_desktop_start EXIT
  trap 'cleanup_linux_desktop_start; trap - EXIT RETURN' RETURN

  sudo systemd-run \
    --quiet \
    --unit=cage-linux-desktop \
    --property=User="$user_name" \
    --property=WorkingDirectory="$home_dir" \
    --property=RuntimeDirectory=cage-linux-desktop \
    --property=RuntimeDirectoryMode=0700 \
    --property=KillMode=control-group \
    --setenv=HOME="$home_dir" \
    /bin/bash "$session_script"

  local has_keyring=0
  if command -v gnome-keyring-daemon >/dev/null 2>&1; then
    has_keyring=1
    local fifo_ready=0
    for _ in $(seq 1 160); do
      if [[ -p /run/cage-linux-desktop/unlock ]]; then
        fifo_ready=1
        break
      fi
      if systemctl is-failed --quiet cage-linux-desktop.service; then
        break
      fi
      sleep 0.1
    done
    if [[ "$fifo_ready" -ne 1 ]]; then
      echo "Linux 桌面密钥环解锁通道未就绪，最近日志：" >&2
      sudo journalctl -u cage-linux-desktop.service -n 40 --no-pager >&2 || true
      return 1
    fi
    # 由子 shell 打开 FIFO，使 timeout 同时覆盖 open 与 write 阶段，避免密钥落盘或进入 argv
    # shellcheck disable=SC2016
    if ! timeout 5 sh -c 'cat >"$1/unlock"' sh /run/cage-linux-desktop; then
      echo "无法向客机密钥环传入解锁密钥，最近日志：" >&2
      sudo journalctl -u cage-linux-desktop.service -n 40 --no-pager >&2 || true
      return 1
    fi
  fi

  for _ in $(seq 1 200); do
    if systemctl is-active --quiet cage-linux-desktop.service && \
       [[ -S /run/cage-linux-desktop/vnc.sock ]] && \
       [[ -s /run/cage-linux-desktop/password ]] && \
       [[ "$has_keyring" -eq 0 || -f /run/cage-linux-desktop/keyring-ready ]]; then
      cage_linux_desktop_start_ok=1
      break
    fi
    if systemctl is-failed --quiet cage-linux-desktop.service; then
      break
    fi
    sleep 0.1
  done
  if [[ "$cage_linux_desktop_start_ok" -ne 1 ]]; then
    echo "Linux 桌面启动超时或密钥环解锁失败，最近日志：" >&2
    sudo journalctl -u cage-linux-desktop.service -n 40 --no-pager >&2 || true
    return 1
  fi
}

cage_linux_desktop_stop() {
  sudo systemctl stop cage-linux-desktop.service 2>/dev/null || true
  sudo systemctl reset-failed cage-linux-desktop.service 2>/dev/null || true
}

cage_linux_desktop_list_apps() {
  local home_dir
  home_dir="$(cage_linux_desktop_home)"
  python3 - "$home_dir" <<'PY'
import json
import os
import subprocess
import sys
from configparser import ConfigParser
from pathlib import Path

home_dir = Path(sys.argv[1])
search_dirs = [
    ("appimage", home_dir / ".local/share/applications"),
    ("system", Path("/usr/share/applications")),
    ("system", Path("/usr/local/share/applications")),
]

seen = set()
apps = []
for source_kind, directory in search_dirs:
    if not directory.is_dir():
        continue
    for entry in sorted(directory.glob("*.desktop")):
        entry_id = entry.name
        if entry_id in seen:
            continue
        parser = ConfigParser(interpolation=None)
        parser.optionxform = str
        try:
            parser.read(entry, encoding="utf-8")
        except Exception:
            continue
        if not parser.has_section("Desktop Entry"):
            continue
        sec = parser["Desktop Entry"]
        if sec.get("Type", "").strip() != "Application":
            continue
        if sec.get("NoDisplay", "").strip().lower() == "true":
            continue
        if sec.get("Hidden", "").strip().lower() == "true":
            continue
        name = sec.get("Name[zh_CN]") or sec.get("Name") or entry_id[:-8]
        comment = sec.get("Comment[zh_CN]") or sec.get("Comment") or ""
        exec_cmd = sec.get("Exec", "").strip()
        if not exec_cmd:
            continue
        categories = [c for c in sec.get("Categories", "").split(";") if c]
        source = "appimage" if (source_kind == "appimage" and entry_id.startswith("cage-app-")) else "system"
        slug = entry_id[len("cage-app-"):-len(".desktop")] if source == "appimage" else ""
        seen.add(entry_id)
        apps.append({
            "id": entry_id,
            "name": name.strip(),
            "comment": comment.strip(),
            "exec": exec_cmd,
            "categories": categories,
            "source": source,
            "slug": slug,
        })

apps.sort(key=lambda item: item["name"].lower())

recommended = [
    "firefox-esr",
    "remmina",
    "wireshark",
    "filezilla",
    "keepassxc",
    "mousepad",
    "synaptic",
]
installed_packages = []
try:
    out = subprocess.check_output(
        ["dpkg-query", "-W", "-f=${Package}\t${Status}\n", *recommended],
        stderr=subprocess.DEVNULL,
        text=True,
    )
    for line in out.splitlines():
        parts = line.split("\t", 1)
        if len(parts) == 2 and parts[1].strip() == "install ok installed":
            installed_packages.append(parts[0].strip())
except Exception:
    # 若某些包尚未安装，dpkg-query 会返回非零但仍输出已安装包；逐个探测保底
    for pkg in recommended:
        res = subprocess.run(["dpkg-query", "-W", "-f=${Status}", pkg], capture_output=True, text=True)
        if res.returncode == 0 and res.stdout.strip() == "install ok installed":
            installed_packages.append(pkg)

print(json.dumps({
    "apps": apps,
    "installed_packages": sorted(set(installed_packages)),
}))
PY
}

# 在客机内安全下载 https:// 安装包或读取已存在的本地文件
cage_linux_fetch_or_path() {
  local source="$1"
  local dest="$2"
  if [[ "$source" == https://* ]]; then
    curl --proto '=https' --proto-redir '=https' -fL --connect-timeout 20 --max-time 600 "$source" -o "$dest"
  else
    if [[ ! -f "$source" ]]; then
      echo "找不到指定的本地安装包：$source" >&2
      return 1
    fi
    cp -f -- "$source" "$dest"
  fi
}

cage_linux_desktop_install_app() {
  local kind="${1:?missing install kind}"
  shift
  local home_dir
  home_dir="$(cage_linux_desktop_home)"

  case "$kind" in
    apt)
      if [[ $# -eq 0 ]]; then
        echo "请提供至少一个 APT 软件包名称。" >&2
        return 1
      fi
      cage_linux_apt_update
      cage_linux_apt_install "$@"
      sudo update-desktop-database >/dev/null 2>&1 || true
      update-desktop-database "$home_dir/.local/share/applications" >/dev/null 2>&1 || true
      ;;
    deb)
      local source="${1:?missing deb source}"
      local deb_file
      cage_deb_stage="$(mktemp -d)"
      trap 'rm -f -- "${cage_deb_stage:-}/package.deb" && rmdir -- "${cage_deb_stage:-}" 2>/dev/null || true; trap - EXIT RETURN' RETURN
      trap 'rm -f -- "${cage_deb_stage:-}/package.deb" && rmdir -- "${cage_deb_stage:-}" 2>/dev/null || true' EXIT
      deb_file="$cage_deb_stage/package.deb"
      cage_linux_fetch_or_path "$source" "$deb_file"
      chmod 0644 "$deb_file"
      cage_linux_apt_update
      sudo env DEBIAN_FRONTEND=noninteractive APT_CONFIG="${CAGE_APT_CONFIG:-/dev/null}" \
        apt-get -o DPkg::Lock::Timeout=60 install -y "$deb_file" </dev/null
      sudo update-desktop-database >/dev/null 2>&1 || true
      update-desktop-database "$home_dir/.local/share/applications" >/dev/null 2>&1 || true
      ;;
    appimage)
      local slug="${1:?missing app slug}"
      local source="${2:?missing appimage source}"
      local apps_dir desktop_dir target_bin desktop_file
      apps_dir="$home_dir/.local/share/cage-apps"
      desktop_dir="$home_dir/.local/share/applications"
      mkdir -p "$apps_dir" "$desktop_dir"
      target_bin="$apps_dir/${slug}.AppImage"
      cage_linux_fetch_or_path "$source" "${target_bin}.tmp"
      chmod 0755 "${target_bin}.tmp"
      mv -f -- "${target_bin}.tmp" "$target_bin"
      desktop_file="$desktop_dir/cage-app-${slug}.desktop"
      cat >"$desktop_file" <<DESKTOP
[Desktop Entry]
Type=Application
Name=$slug
Comment=Cage AppImage 应用
Exec=$target_bin --no-sandbox %U
Terminal=false
Categories=Utility;
StartupNotify=true
DESKTOP
      chmod 0644 "$desktop_file"
      update-desktop-database "$desktop_dir" >/dev/null 2>&1 || true
      ;;
    *)
      echo "不支持的安装类型：$kind" >&2
      return 2
      ;;
  esac
}

cage_linux_desktop_uninstall_app() {
  local kind="${1:?missing uninstall kind}"
  local target="${2:?missing uninstall target}"
  local home_dir
  home_dir="$(cage_linux_desktop_home)"

  case "$kind" in
    apt)
      sudo env DEBIAN_FRONTEND=noninteractive APT_CONFIG="${CAGE_APT_CONFIG:-/dev/null}" \
        apt-get -o DPkg::Lock::Timeout=60 remove -y "$target" </dev/null
      sudo update-desktop-database >/dev/null 2>&1 || true
      ;;
    appimage)
      if [[ ! "$target" =~ ^[a-z0-9][a-z0-9_-]{0,63}$ ]]; then
        echo "无效的 AppImage 标识：$target" >&2
        return 2
      fi
      rm -f -- "$home_dir/.local/share/cage-apps/${target}.AppImage" \
        "$home_dir/.local/share/applications/cage-app-${target}.desktop"
      update-desktop-database "$home_dir/.local/share/applications" >/dev/null 2>&1 || true
      ;;
    *)
      echo "不支持的卸载类型：$kind" >&2
      return 2
      ;;
  esac
}

cage_linux_desktop_launch_app() {
  local desktop_id="${1:?missing desktop_id}"
  if ! systemctl is-active --quiet cage-linux-desktop.service; then
    echo "请先启动 Linux 桌面。" >&2
    return 1
  fi
  local home_dir dbus_addr=""
  home_dir="$(cage_linux_desktop_home)"
  if [[ -r /run/cage-linux-desktop/dbus-address ]]; then
    dbus_addr="$(cat /run/cage-linux-desktop/dbus-address 2>/dev/null || true)"
  fi
  python3 - "$desktop_id" "$home_dir" "$dbus_addr" <<'PY'
import os
import shlex
import shutil
import subprocess
import sys
from configparser import ConfigParser
from pathlib import Path

desktop_id, home_dir, dbus_addr = sys.argv[1], sys.argv[2], sys.argv[3]
env = os.environ.copy()
env["HOME"] = home_dir
env["DISPLAY"] = ":79"
env["XAUTHORITY"] = "/run/cage-linux-desktop/Xauthority"
env["XDG_RUNTIME_DIR"] = "/run/cage-linux-desktop"
env["XDG_CURRENT_DESKTOP"] = "XFCE"
env["XDG_SESSION_TYPE"] = "x11"
if dbus_addr:
    env["DBUS_SESSION_BUS_ADDRESS"] = dbus_addr

# 查找目标 .desktop 文件以校验其存在并兼容无 gtk-launch 的兜底拉起
candidates = [
    Path(home_dir) / ".local/share/applications" / desktop_id,
    Path("/usr/share/applications") / desktop_id,
    Path("/usr/local/share/applications") / desktop_id,
]
entry = next((p for p in candidates if p.is_file()), None)
if entry is None:
    sys.stderr.write(f"找不到桌面应用入口：{desktop_id}\n")
    sys.exit(1)

gtk_launch = shutil.which("gtk-launch")
if gtk_launch:
    subprocess.Popen(
        [gtk_launch, desktop_id],
        env=env,
        cwd=home_dir,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        start_new_session=True,
    )
    sys.exit(0)

parser = ConfigParser(interpolation=None)
parser.optionxform = str
parser.read(entry, encoding="utf-8")
exec_line = parser.get("Desktop Entry", "Exec", fallback="").strip()
if not exec_line:
    sys.stderr.write(f"应用入口缺少 Exec 命令：{desktop_id}\n")
    sys.exit(1)

tokens = [t for t in shlex.split(exec_line) if t not in {"%f", "%F", "%u", "%U", "%i", "%c", "%k", "%d", "%D", "%n", "%N", "%v", "%m"}]
if not tokens:
    sys.stderr.write(f"无法解析应用启动命令：{desktop_id}\n")
    sys.exit(1)

subprocess.Popen(
    tokens,
    env=env,
    cwd=home_dir,
    stdin=subprocess.DEVNULL,
    stdout=subprocess.DEVNULL,
    stderr=subprocess.DEVNULL,
    start_new_session=True,
)
PY
}

linux_desktop_main() {
  local action="${1:?missing action}"
  shift
  case "$action" in
    status) cage_linux_desktop_status ;;
    install) cage_linux_desktop_install ;;
    start) cage_linux_desktop_start ;;
    stop) cage_linux_desktop_stop ;;
    list-apps) cage_linux_desktop_list_apps ;;
    install-app) cage_linux_desktop_install_app "$@" ;;
    uninstall-app) cage_linux_desktop_uninstall_app "$@" ;;
    launch-app) cage_linux_desktop_launch_app "$@" ;;
    *)
      echo "未知的 Linux 桌面操作：$action" >&2
      return 2
      ;;
  esac
}
