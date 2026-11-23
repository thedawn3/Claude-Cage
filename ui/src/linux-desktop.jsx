import React, { useEffect, useRef, useState } from "react";
import {
  Download,
  Globe,
  LayoutGrid,
  PackagePlus,
  Play,
  Plus,
  RefreshCw,
  Trash2,
  X,
} from "lucide-react";
import { api, native, nativeAvailable } from "./api";
import { runtimeSocketURL } from "./client-context.mjs";
import { DesktopToolbar, useDesktopZoom } from "./claude-desktop";
import { SafetyMessage } from "./safety-message";
import { shareClipboard } from "./shared-clipboard.mjs";
import { RemoteView } from "./views";
import { useWindowVisibility } from "./window-visibility";
import { useTranslation } from "./interface-language.mjs";
import "./claude-desktop.css";
import "./linux-desktop.css";

const ACTIVE_INSTANCE_STORAGE_KEY = "cage-linux-desktop-active-instance";

function loadSavedInstanceID() {
  try {
    return localStorage.getItem(ACTIVE_INSTANCE_STORAGE_KEY) || "";
  } catch {
    return "";
  }
}

function saveInstanceID(id) {
  try {
    if (id) localStorage.setItem(ACTIVE_INSTANCE_STORAGE_KEY, id);
    else localStorage.removeItem(ACTIVE_INSTANCE_STORAGE_KEY);
  } catch {
    // 忽略受限环境存储失败
  }
}

// Linux 完整桌面（XFCE4）——支持默认共享桌面与多实例强隔离网络桌面切换，及任意桌面应用管理。
export function LinuxDesktop({
  status,
  visible,
  remoteRef,
  onStatus,
  onFallback,
  onConfirm,
  onDetails,
  onExpand,
  sidebarCollapsed,
  onIsolatedChange,
}) {
  const tr = useTranslation();
  const [zoom, setZoom] = useDesktopZoom();
  const windowVisible = useWindowVisibility();
  const screenVisible = visible && windowVisible;
  const [catalog, setCatalog] = useState(null);
  const [activeId, setActiveId] = useState(loadSavedInstanceID);
  const [proxySources, setProxySources] = useState([]);
  const [error, setError] = useState("");
  const [statusError, setStatusError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [jobID, setJobID] = useState("");
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerTab, setDrawerTab] = useState("install");
  const [appsData, setAppsData] = useState({ apps: [], recommended: [] });
  const [appsLoading, setAppsLoading] = useState(false);
  const [aptInput, setAptInput] = useState("");
  const [customKind, setCustomKind] = useState("deb");
  const [customName, setCustomName] = useState("");
  const [customSource, setCustomSource] = useState("");
  const [appFilter, setAppFilter] = useState("");
  const [instanceModal, setInstanceModal] = useState(null); // null | { mode: "create" | "edit", id?, name, proxyNodeID }
  const openedRef = useRef({});
  const statusRequest = useRef(null);
  const statusRevision = useRef(0);
  const clipboardRef = useRef(null);
  const clipboardReadyRef = useRef(false);
  const clipboardVisibleRef = useRef(screenVisible);
  clipboardVisibleRef.current = screenVisible;

  const instances = catalog?.instances || [];
  const activeInstance = activeId
    ? instances.find((item) => item.id === activeId) || null
    : null;
  const effectiveActiveId = activeInstance ? activeInstance.id : "";
  const desktop = catalog
    ? effectiveActiveId
      ? {
          installed: catalog.installed,
          version: catalog.version,
          running: Boolean(activeInstance?.running),
          failed: Boolean(activeInstance?.failed),
          display_scale: activeInstance?.display_scale || 1,
          failure_reason: activeInstance?.failure_reason || "",
        }
      : catalog.default
    : null;

  const desktopPrefix = effectiveActiveId
    ? `/linux-desktop/instances/${effectiveActiveId}`
    : "/linux-desktop";

  const ownJob = status.job?.kind?.startsWith("linux-desktop");
  const busy = submitting || Boolean(status.job?.running) || Boolean(jobID);

  useEffect(() => {
    onIsolatedChange?.(Boolean(effectiveActiveId));
    return () => onIsolatedChange?.(false);
  }, [effectiveActiveId, onIsolatedChange]);

  const selectInstance = (id) => {
    setError("");
    setActiveId(id);
    saveInstanceID(id);
  };

  const refresh = async (valid = () => true) => {
    const revision = statusRevision.current;
    const request = (statusRequest.current ??= api("/linux-desktop/instances"));
    try {
      const value = await request;
      if (!valid() || revision !== statusRevision.current) return null;
      setCatalog(value);
      setStatusError("");
      if (
        activeId &&
        Array.isArray(value?.instances) &&
        !value.instances.some((item) => item.id === activeId)
      ) {
        setActiveId("");
        saveInstanceID("");
      }
      return value;
    } catch (e) {
      if (valid() && revision === statusRevision.current) {
        setStatusError(e.message);
      }
      return null;
    } finally {
      if (statusRequest.current === request) statusRequest.current = null;
    }
  };

  const refreshProxySources = async () => {
    try {
      const data = await api("/proxy");
      setProxySources(Array.isArray(data?.sources) ? data.sources : []);
    } catch {
      // 节点列表加载失败不阻塞主桌面展示
    }
  };

  const refreshApps = async (targetID = effectiveActiveId) => {
    if (!status.vm_running) return;
    const prefix = targetID
      ? `/linux-desktop/instances/${targetID}`
      : "/linux-desktop";
    setAppsLoading(true);
    try {
      const data = await api(`${prefix}/apps`);
      setAppsData({
        apps: Array.isArray(data?.apps) ? data.apps : [],
        recommended: Array.isArray(data?.recommended) ? data.recommended : [],
      });
    } catch (e) {
      setError(e.message);
    } finally {
      setAppsLoading(false);
    }
  };

  const runAction = async (action, targetID = effectiveActiveId) => {
    statusRevision.current++;
    statusRequest.current = null;
    setSubmitting(true);
    setError("");
    const path =
      action === "install" || !targetID
        ? `/linux-desktop/${action}`
        : `/linux-desktop/instances/${targetID}/${action}`;
    try {
      const job = await api(path, {});
      setJobID(job.id);
    } catch (e) {
      setError(e.message);
    } finally {
      setSubmitting(false);
    }
  };

  const submitAppJob = async (path, body) => {
    setSubmitting(true);
    setError("");
    try {
      const job = await api(path, body);
      setJobID(job.id);
    } catch (e) {
      setError(e.message);
    } finally {
      setSubmitting(false);
    }
  };

  const handleInstallApt = async (packages) => {
    if (!packages.length) {
      setError("请输入至少一个 Debian 软件包名称");
      return;
    }
    await submitAppJob("/linux-desktop/apps/install", {
      kind: "apt",
      packages,
    });
  };

  const handleInstallCustom = async (event) => {
    event.preventDefault();
    const source = customSource.trim();
    if (!source) {
      setError("请填写安装包路径或 https:// 下载地址");
      return;
    }
    if (customKind === "appimage") {
      const name = customName.trim();
      if (!name) {
        setError("请为 AppImage 应用填写英文标识名称（例如 obsidian）");
        return;
      }
      await submitAppJob("/linux-desktop/apps/install", {
        kind: "appimage",
        name,
        source,
        instance_id: effectiveActiveId || undefined,
      });
      return;
    }
    await submitAppJob("/linux-desktop/apps/install", {
      kind: "deb",
      source,
    });
  };

  const handleLaunchApp = async (desktopID, label) => {
    setError("");
    try {
      if (!desktop?.running) {
        onStatus?.("请先启动当前 Linux 桌面后再打开应用");
        return;
      }
      await api(`${desktopPrefix}/apps/launch`, { desktop_id: desktopID });
      onStatus?.(`已在当前桌面中启动 ${label || desktopID}`);
    } catch (e) {
      setError(e.message);
    }
  };

  const handleUninstallApp = async (kind, target, label) => {
    if (
      !(await onConfirm({
        title: `卸载 ${label || target}？`,
        body: "将从客机环境中移除该应用文件。",
        confirm: "确认卸载",
      }))
    ) {
      return;
    }
    await submitAppJob("/linux-desktop/apps/uninstall", {
      kind,
      target,
      instance_id:
        kind === "appimage" && effectiveActiveId ? effectiveActiveId : undefined,
    });
  };

  const openCreateModal = () => {
    void refreshProxySources();
    setInstanceModal({
      mode: "create",
      name: "",
      proxyNodeID: "",
    });
  };

  const openEditModal = () => {
    if (!activeInstance) return;
    void refreshProxySources();
    setInstanceModal({
      mode: "edit",
      id: activeInstance.id,
      name: activeInstance.name,
      proxyNodeID: activeInstance.proxy_node_id || "",
      originalProxyNodeID: activeInstance.proxy_node_id || "",
      running: Boolean(activeInstance.running),
    });
  };

  const handleSaveInstance = async (event) => {
    event.preventDefault();
    if (!instanceModal) return;
    const name = instanceModal.name.trim();
    if (!name) {
      setError("桌面名称不能为空");
      return;
    }
    setSubmitting(true);
    setError("");
    try {
      if (instanceModal.mode === "create") {
        const created = await api("/linux-desktop/instances", {
          name,
          proxy_node_id: instanceModal.proxyNodeID,
        });
        setInstanceModal(null);
        selectInstance(created.id);
        await refresh();
        onStatus?.(`已创建隔离桌面「${created.name}」`);
      } else {
        const updated = await api(
          `/linux-desktop/instances/${instanceModal.id}`,
          {
            name,
            proxy_node_id: instanceModal.proxyNodeID,
          },
        );
        setInstanceModal(null);
        await refresh();
        onStatus?.(`已更新隔离桌面「${updated.name}」`);
      }
    } catch (e) {
      setError(e.message);
    } finally {
      setSubmitting(false);
    }
  };

  const handleDeleteInstance = async () => {
    if (!instanceModal || instanceModal.mode !== "edit") return;
    if (
      !(await onConfirm({
        title: `删除隔离桌面「${instanceModal.name}」？`,
        body: "将停止该桌面会话并彻底清理其独立主目录、浏览器配置与密钥环数据（已安装的全局 APT 软件保留）。",
        confirm: "确认删除",
      }))
    ) {
      return;
    }
    const targetID = instanceModal.id;
    setInstanceModal(null);
    setSubmitting(true);
    setError("");
    try {
      const job = await api(
        `/linux-desktop/instances/${targetID}`,
        undefined,
        "DELETE",
      );
      setJobID(job.id);
      if (effectiveActiveId === targetID) {
        selectInstance("");
      }
    } catch (e) {
      setError(e.message);
    } finally {
      setSubmitting(false);
    }
  };

  // 轮询默认桌面与隔离实例列表；仅在首次进入对应实例时自动拉起未失败的已安装桌面
  useEffect(() => {
    if (!screenVisible || status.job?.running) return;
    let disposed = false;
    let timer;
    const poll = async () => {
      const value = await refresh(() => !disposed);
      if (disposed) return;
      if (value && status.vm_running && value.installed) {
        const key = effectiveActiveId || "default";
        const targetState = effectiveActiveId
          ? value.instances?.find((i) => i.id === effectiveActiveId)
          : value.default;
        if (!openedRef.current[key]) {
          openedRef.current[key] = true;
          if (
            targetState &&
            !targetState.running &&
            !targetState.failed &&
            !jobID
          ) {
            await runAction("start", effectiveActiveId);
          }
        }
      }
      if (!disposed) timer = setTimeout(poll, 5000);
    };
    poll();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [screenVisible, status.vm_running, status.job?.running, effectiveActiveId]);

  useEffect(() => {
    if (!jobID || status.job?.id !== jobID || status.job.running) return;
    setJobID("");
    if (status.job.error) {
      setError(status.job.error);
      void refresh();
      return;
    }
    if (status.job.kind === "linux-desktop-install") {
      void runAction("start", effectiveActiveId);
      return;
    }
    if (
      status.job.kind === "linux-desktop-app-install" ||
      status.job.kind === "linux-desktop-app-uninstall"
    ) {
      setAptInput("");
      setCustomSource("");
      setCustomName("");
      onStatus?.("应用变更已完成");
      void refreshApps();
      return;
    }
    void refresh();
  }, [status.job]);

  useEffect(() => {
    if (drawerOpen && desktop?.installed && status.vm_running) {
      void refreshApps();
    }
  }, [drawerOpen, desktop?.installed, status.vm_running, effectiveActiveId]);

  // 当选中并运行隔离桌面实例时，接管独立剪贴板 WebSocket，与默认/Claude 桌面完全隔离
  useEffect(() => {
    if (
      !effectiveActiveId ||
      !activeInstance?.running ||
      !status.vm_running ||
      !screenVisible ||
      !nativeAvailable()
    ) {
      clipboardReadyRef.current = false;
      return;
    }
    clipboardReadyRef.current = false;
    const clipboard = shareClipboard({
      connect: () =>
        new WebSocket(
          runtimeSocketURL(
            `/linux-desktop/instances/${effectiveActiveId}/clipboard`,
          ),
        ),
      native,
      onStatus,
      setActive: (active) => {
        clipboardReadyRef.current = Boolean(active);
      },
      isVisible: () => clipboardVisibleRef.current,
    });
    clipboardRef.current = clipboard;
    return () => {
      clipboardReadyRef.current = false;
      clipboardRef.current = null;
      clipboard.dispose();
    };
  }, [
    effectiveActiveId,
    activeInstance?.running,
    status.vm_running,
    screenVisible,
  ]);

  useEffect(() => {
    clipboardRef.current?.setVisible(screenVisible);
  }, [screenVisible]);

  const filteredApps = appsData.apps.filter((item) => {
    const q = appFilter.trim().toLowerCase();
    if (!q) return true;
    return (
      item.name.toLowerCase().includes(q) ||
      item.id.toLowerCase().includes(q) ||
      (item.comment || "").toLowerCase().includes(q)
    );
  });

  const activeRouteLabel = effectiveActiveId
    ? activeInstance.proxy_node_id
      ? activeInstance.node_available
        ? activeInstance.proxy_node_name || "专属节点"
        : "绑定节点已失效"
      : "全局出口"
    : "全局出口";

  return (
    <section className="claude-desktop-view" aria-label="Linux 桌面">
      <DesktopToolbar
        desktop={desktop}
        platform={
          effectiveActiveId
            ? `独立隔离 · ${activeRouteLabel}`
            : "Debian 13 · XFCE4"
        }
        title={activeInstance ? activeInstance.name : "Linux 桌面"}
        stopConfirmTitle={`关闭 ${activeInstance ? activeInstance.name : "Linux 桌面"}？`}
        zoom={zoom}
        setZoom={setZoom}
        onConfirm={onConfirm}
        onStop={() => runAction("stop", effectiveActiveId)}
        busy={busy}
        refresh={() => refresh()}
        sidebarCollapsed={sidebarCollapsed}
        onExpand={onExpand}
      >
        {desktop?.installed && (
          <button
            className="quiet-button"
            disabled={!status.vm_running}
            onClick={() => setDrawerOpen(true)}
          >
            <PackagePlus size={15} />
            应用管理
          </button>
        )}
      </DesktopToolbar>

      <div className="linux-instance-bar" aria-label="Linux 桌面实例与出口切换">
        <div className="linux-instance-tabs">
          <button
            type="button"
            className={`linux-instance-tab ${!effectiveActiveId ? "active" : ""}`}
            onClick={() => selectInstance("")}
          >
            <span
              className={`linux-instance-dot ${
                catalog?.default?.running
                  ? "running"
                  : catalog?.default?.failed
                    ? "failed"
                    : ""
              }`}
            />
            <span className="linux-instance-name">默认桌面</span>
            <span className="linux-instance-route">全局出口</span>
          </button>

          {instances.map((item) => {
            const routeText = item.proxy_node_id
              ? item.node_available
                ? item.proxy_node_name || "专属节点"
                : "节点不可用"
              : "全局出口";
            return (
              <button
                type="button"
                key={item.id}
                className={`linux-instance-tab ${
                  effectiveActiveId === item.id ? "active" : ""
                }`}
                onClick={() => selectInstance(item.id)}
              >
                <span
                  className={`linux-instance-dot ${
                    item.running ? "running" : item.failed ? "failed" : ""
                  }`}
                />
                <span className="linux-instance-name">{item.name}</span>
                <span className="linux-instance-route">{routeText}</span>
              </button>
            );
          })}
        </div>

        <div className="linux-instance-actions">
          {activeInstance && (
            <button
              type="button"
              className="quiet-button"
              disabled={busy}
              onClick={openEditModal}
            >
              <Globe size={14} />
              网络设置
            </button>
          )}
          {catalog?.isolated_supported !== false && (
            <button
              type="button"
              className="quiet-button"
              disabled={busy}
              onClick={openCreateModal}
            >
              <Plus size={14} />
              新建隔离桌面
            </button>
          )}
        </div>
      </div>

      {(error || statusError || desktop?.failed) && (
        <div className="connection-banner" role="alert">
          <SafetyMessage
            message={
              error ||
              statusError ||
              (desktop?.failure_reason === "oom-kill"
                ? "环境内存不足，Linux 桌面已被系统关闭。请在设置中调整计算资源后重新启动。"
                : "Linux 桌面未能启动，可点击重试或查看操作详情。")
            }
          />
          <button onClick={onDetails}>{tr("操作详情")}</button>
        </div>
      )}

      {busy && ownJob && (
        <div className="desktop-progress" role="status">
          <RefreshCw size={16} className="spin" />
          {status.job.message}
          <button className="text-button" onClick={onDetails}>
            {tr("查看进度")}
          </button>
        </div>
      )}

      <div className="desktop-screen">
        {desktop?.running && status.vm_running ? (
          <RemoteView
            key={effectiveActiveId || "default"}
            ref={remoteRef}
            desktop
            apiPrefix={desktopPrefix}
            clipboardActive={
              effectiveActiveId ? () => clipboardReadyRef.current : undefined
            }
            syncClipboard={
              effectiveActiveId
                ? async () => {
                    const cb = clipboardRef.current;
                    if (!cb || !clipboardReadyRef.current) {
                      throw new Error("剪贴板连接尚未就绪");
                    }
                    await cb.sync();
                  }
                : undefined
            }
            zoom={zoom}
            visible={visible}
            keyboard={status.keyboard}
            onStatus={onStatus}
            onFallback={onFallback}
          />
        ) : (
          <div className="desktop-empty">
            <LayoutGrid size={36} />
            <h2>
              {!desktop?.installed
                ? "在 Cage 中启用 Linux 完整桌面"
                : activeInstance
                  ? `启动隔离桌面「${activeInstance.name}」`
                  : "Linux 完整桌面（XFCE4）"}
            </h2>
            <p>
              {activeInstance
                ? `该桌面拥有独立主目录、独立密钥环与独立剪贴板会话，互不读取默认桌面与 Claude Desktop 数据；当前出站策略：${activeRouteLabel}。`
                : "在隔离的 Debian 13 客机中运行完整 XFCE4 桌面环境，可自由安装并打开任意 Linux 图形应用（支持 APT、.deb、.AppImage 与 Synaptic 图形软件管理）。"}
            </p>
            <p className="desktop-note">
              {activeInstance?.proxy_node_id
                ? "启动后，该桌面内所有应用与浏览器的 TCP/DNS 流量均通过独立网络命名空间强制走向指定代理节点，并自动对齐节点时区，绝不回落全局出口。"
                : "桌面内所有应用与终端的网络流量仍强制经过 Cage 内置 Mihomo 代理链与 Fail-Closed 安全门禁，不会泄露宿主机真实网络与本地文件。"}
            </p>
            <div className="desktop-actions">
              {desktop && (
                <button
                  className="primary"
                  disabled={busy || !status.vm_running}
                  onClick={() =>
                    runAction(
                      desktop.installed ? "start" : "install",
                      effectiveActiveId,
                    )
                  }
                >
                  {desktop.installed ? (
                    <Play size={16} />
                  ) : (
                    <Download size={16} />
                  )}
                  {desktop.installed
                    ? activeInstance
                      ? `启动 ${activeInstance.name}`
                      : "启动 Linux 桌面"
                    : "安装完整 Linux 桌面"}
                </button>
              )}
              {desktop?.installed && !effectiveActiveId && (
                <button
                  className="quiet-button"
                  disabled={busy || !status.vm_running}
                  onClick={() => runAction("install")}
                >
                  更新 / 修复桌面组件
                </button>
              )}
              {!desktop && (
                <button
                  className="quiet-button"
                  disabled={busy}
                  onClick={() => refresh()}
                >
                  重新读取状态
                </button>
              )}
            </div>
          </div>
        )}
      </div>

      {drawerOpen && (
        <div
          className="linux-desktop-drawer-backdrop"
          onClick={() => setDrawerOpen(false)}
        >
          <aside
            className="linux-desktop-drawer"
            aria-label="Linux 桌面应用管理"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="linux-desktop-drawer-header">
              <h3>
                桌面应用安装与管理
                {activeInstance ? ` · ${activeInstance.name}` : ""}
              </h3>
              <button
                className="icon-button"
                aria-label="关闭应用管理"
                onClick={() => setDrawerOpen(false)}
              >
                <X size={16} />
              </button>
            </div>

            <div className="linux-desktop-drawer-tabs">
              <button
                className={drawerTab === "install" ? "active" : ""}
                onClick={() => setDrawerTab("install")}
              >
                安装应用
              </button>
              <button
                className={drawerTab === "installed" ? "active" : ""}
                onClick={() => setDrawerTab("installed")}
              >
                已安装应用（{appsData.apps.length}）
              </button>
            </div>

            <div className="linux-desktop-drawer-body">
              {drawerTab === "install" ? (
                <>
                  <div className="linux-app-section">
                    <h4>通过 APT 包名安装任意软件</h4>
                    <p className="linux-app-hint">
                      输入 Debian 13 ARM64 软件源中的任意包名（多个包名用空格分隔），全程经客机代理安装；系统软件安装后所有桌面实例均可使用。
                    </p>
                    <form
                      className="linux-app-form-row"
                      onSubmit={(e) => {
                        e.preventDefault();
                        const pkgs = aptInput
                          .trim()
                          .split(/\s+/)
                          .filter(Boolean);
                        void handleInstallApt(pkgs);
                      }}
                    >
                      <input
                        type="text"
                        value={aptInput}
                        onChange={(e) => setAptInput(e.target.value)}
                        placeholder="例如：firefox-esr wireshark remmina"
                        disabled={busy}
                      />
                      <button
                        type="submit"
                        className="primary"
                        disabled={busy || !aptInput.trim()}
                      >
                        安装
                      </button>
                    </form>
                  </div>

                  <div className="linux-app-section">
                    <h4>安装自定义 .deb / .AppImage</h4>
                    <p className="linux-app-hint">
                      填写客机内绝对路径或 https:// 下载地址；AppImage 将安装到当前选中的桌面实例目录并注册启动菜单。
                    </p>
                    <form
                      onSubmit={handleInstallCustom}
                      style={{
                        display: "flex",
                        flexDirection: "column",
                        gap: 8,
                      }}
                    >
                      <div className="linux-app-form-row">
                        <select
                          value={customKind}
                          onChange={(e) => setCustomKind(e.target.value)}
                          disabled={busy}
                          style={{ flex: "0 0 130px" }}
                        >
                          <option value="deb">.deb 安装包</option>
                          <option value="appimage">.AppImage</option>
                        </select>
                        {customKind === "appimage" && (
                          <input
                            type="text"
                            value={customName}
                            onChange={(e) => setCustomName(e.target.value)}
                            placeholder="应用标识（小写英文，如 cursor）"
                            disabled={busy}
                          />
                        )}
                      </div>
                      <div className="linux-app-form-row">
                        <input
                          type="text"
                          value={customSource}
                          onChange={(e) => setCustomSource(e.target.value)}
                          placeholder="https://... 或客机内 /home/... 路径"
                          disabled={busy}
                        />
                        <button
                          type="submit"
                          className="primary"
                          disabled={busy || !customSource.trim()}
                        >
                          下载安装
                        </button>
                      </div>
                    </form>
                  </div>

                  <div className="linux-app-section">
                    <div
                      style={{
                        display: "flex",
                        alignItems: "center",
                        justifyContent: "space-between",
                      }}
                    >
                      <h4>常用运维与桌面应用</h4>
                      <button
                        className="icon-button"
                        disabled={appsLoading}
                        onClick={() => void refreshApps()}
                        aria-label={tr("刷新")}
                      >
                        <RefreshCw
                          size={14}
                          className={appsLoading ? "spin" : undefined}
                        />
                      </button>
                    </div>
                    <div className="linux-app-list">
                      {appsData.recommended.map((item) => (
                        <div className="linux-app-item" key={item.package}>
                          <div className="linux-app-meta">
                            <strong>{item.name}</strong>
                            <span>
                              {item.package} · {item.description}
                            </span>
                          </div>
                          <div className="linux-app-item-actions">
                            {item.installed ? (
                              <>
                                <span className="linux-app-badge">已安装</span>
                                {item.desktop_id && (
                                  <button
                                    className="quiet-button"
                                    disabled={!desktop?.running}
                                    onClick={() =>
                                      void handleLaunchApp(
                                        item.desktop_id,
                                        item.name,
                                      )
                                    }
                                  >
                                    打开
                                  </button>
                                )}
                              </>
                            ) : (
                              <button
                                className="quiet-button"
                                disabled={busy}
                                onClick={() =>
                                  void handleInstallApt([item.package])
                                }
                              >
                                安装
                              </button>
                            )}
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </>
              ) : (
                <>
                  <div className="linux-app-form-row">
                    <input
                      type="text"
                      value={appFilter}
                      onChange={(e) => setAppFilter(e.target.value)}
                      placeholder="搜索已安装的桌面应用…"
                    />
                    <button
                      className="quiet-button"
                      disabled={appsLoading}
                      onClick={() => void refreshApps()}
                    >
                      刷新
                    </button>
                  </div>
                  <div className="linux-app-list">
                    {filteredApps.map((item) => (
                      <div className="linux-app-item" key={item.id}>
                        <div className="linux-app-meta">
                          <strong>{item.name}</strong>
                          <span>
                            {item.id}
                            {item.comment ? ` · ${item.comment}` : ""}
                          </span>
                        </div>
                        <div className="linux-app-item-actions">
                          <button
                            className="quiet-button"
                            disabled={!desktop?.running}
                            onClick={() =>
                              void handleLaunchApp(item.id, item.name)
                            }
                          >
                            打开
                          </button>
                          {item.source === "appimage" && item.slug && (
                            <button
                              className="icon-button"
                              title="卸载该 AppImage"
                              disabled={busy}
                              onClick={() =>
                                void handleUninstallApp(
                                  "appimage",
                                  item.slug,
                                  item.name,
                                )
                              }
                            >
                              <Trash2 size={14} />
                            </button>
                          )}
                        </div>
                      </div>
                    ))}
                    {!filteredApps.length && (
                      <p className="linux-app-hint">
                        {appsLoading
                          ? "正在读取应用列表…"
                          : "暂无匹配的桌面应用。"}
                      </p>
                    )}
                  </div>
                </>
              )}
            </div>
          </aside>
        </div>
      )}

      {instanceModal && (
        <div
          className="linux-instance-modal-backdrop"
          onClick={() => setInstanceModal(null)}
        >
          <form
            className="linux-instance-modal"
            onClick={(e) => e.stopPropagation()}
            onSubmit={handleSaveInstance}
          >
            <div className="linux-instance-modal-header">
              <h3>
                {instanceModal.mode === "create"
                  ? "新建隔离 Linux 桌面"
                  : "实例与网络出口设置"}
              </h3>
              <button
                type="button"
                className="icon-button"
                aria-label="关闭弹窗"
                onClick={() => setInstanceModal(null)}
              >
                <X size={16} />
              </button>
            </div>

            <div className="linux-instance-field">
              <label>桌面名称</label>
              <input
                type="text"
                value={instanceModal.name}
                onChange={(e) =>
                  setInstanceModal({ ...instanceModal, name: e.target.value })
                }
                placeholder="例如：运维桌面（住宅）"
                maxLength={64}
                autoFocus
              />
            </div>

            <div className="linux-instance-field">
              <label>出站代理节点</label>
              <select
                value={instanceModal.proxyNodeID}
                disabled={
                  instanceModal.mode === "edit" && instanceModal.running
                }
                onChange={(e) =>
                  setInstanceModal({
                    ...instanceModal,
                    proxyNodeID: e.target.value,
                  })
                }
              >
                <option value="">共享 Cage 全局出口</option>
                {proxySources.map((src) => (
                  <optgroup key={src.id} label={src.name}>
                    {(src.nodes || []).map((node) => (
                      <option key={node.id} value={node.id}>
                        {node.name} ({node.type})
                      </option>
                    ))}
                  </optgroup>
                ))}
              </select>
              <p className="linux-app-hint">
                {instanceModal.mode === "edit" && instanceModal.running
                  ? "当前实例运行中；如需切换代理节点，请先在工具栏关闭该桌面实例。"
                  : "选择具体代理节点后，该桌面会在独立网络命名空间中直连指定节点出口，不影响 Claude 或默认桌面出口。"}
              </p>
            </div>

            <div className="linux-instance-modal-footer">
              {instanceModal.mode === "edit" && (
                <button
                  type="button"
                  className="quiet-button"
                  disabled={busy}
                  onClick={handleDeleteInstance}
                >
                  <Trash2 size={14} />
                  删除实例
                </button>
              )}
              <div className="linux-instance-modal-footer-right">
                <button
                  type="button"
                  className="quiet-button"
                  onClick={() => setInstanceModal(null)}
                >
                  取消
                </button>
                <button
                  type="submit"
                  className="primary"
                  disabled={submitting || !instanceModal.name.trim()}
                >
                  {instanceModal.mode === "create" ? "创建" : "保存"}
                </button>
              </div>
            </div>
          </form>
        </div>
      )}
    </section>
  );
}
