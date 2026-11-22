import React, { useEffect, useRef, useState } from "react";
import {
  Download,
  LayoutGrid,
  PackagePlus,
  Play,
  RefreshCw,
  Trash2,
  X,
} from "lucide-react";
import { api } from "./api";
import { DesktopToolbar, useDesktopZoom } from "./claude-desktop";
import { SafetyMessage } from "./safety-message";
import { RemoteView } from "./views";
import { useWindowVisibility } from "./window-visibility";
import { useTranslation } from "./interface-language.mjs";
import "./claude-desktop.css";
import "./linux-desktop.css";

// Linux 完整桌面（XFCE4）及任意桌面应用管理视图。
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
}) {
  const tr = useTranslation();
  const [zoom, setZoom] = useDesktopZoom();
  const windowVisible = useWindowVisibility();
  const screenVisible = visible && windowVisible;
  const [desktop, setDesktop] = useState(null);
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
  const opened = useRef(false);
  const statusRequest = useRef(null);
  const statusRevision = useRef(0);

  const ownJob = status.job?.kind?.startsWith("linux-desktop");
  const busy = submitting || Boolean(status.job?.running) || Boolean(jobID);

  const refresh = async (valid = () => true) => {
    const revision = statusRevision.current;
    const request = (statusRequest.current ??= api("/linux-desktop"));
    try {
      const value = await request;
      if (!valid() || revision !== statusRevision.current) return null;
      setDesktop(value);
      setStatusError("");
      return value;
    } catch (e) {
      if (valid() && revision === statusRevision.current) setStatusError(e.message);
      return null;
    } finally {
      if (statusRequest.current === request) statusRequest.current = null;
    }
  };

  const refreshApps = async () => {
    if (!status.vm_running) return;
    setAppsLoading(true);
    try {
      const data = await api("/linux-desktop/apps");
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

  const runAction = async (action) => {
    statusRevision.current++;
    statusRequest.current = null;
    setSubmitting(true);
    setError("");
    try {
      const job = await api(`/linux-desktop/${action}`, {});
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
        onStatus?.("请先启动 Linux 桌面后再打开应用");
        return;
      }
      await api("/linux-desktop/apps/launch", { desktop_id: desktopID });
      onStatus?.(`已在 Linux 桌面中启动 ${label || desktopID}`);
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
    await submitAppJob("/linux-desktop/apps/uninstall", { kind, target });
  };

  useEffect(() => {
    if (!screenVisible || !status.vm_running || status.job?.running) return;
    let disposed = false;
    let timer;
    const poll = async () => {
      const value = await refresh(() => !disposed);
      if (disposed) return;
      if (value && !opened.current) {
        opened.current = true;
        if (value.installed && !value.running && !value.failed && !jobID) {
          await runAction("start");
        }
      }
      if (!disposed) timer = setTimeout(poll, 5000);
    };
    poll();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [screenVisible, status.vm_running, status.job?.running]);

  useEffect(() => {
    if (!jobID || status.job?.id !== jobID || status.job.running) return;
    setJobID("");
    if (status.job.error) {
      setError(status.job.error);
      return;
    }
    if (status.job.kind === "linux-desktop-install") {
      void runAction("start");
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
  }, [drawerOpen, desktop?.installed, status.vm_running]);

  const filteredApps = appsData.apps.filter((item) => {
    const q = appFilter.trim().toLowerCase();
    if (!q) return true;
    return (
      item.name.toLowerCase().includes(q) ||
      item.id.toLowerCase().includes(q) ||
      (item.comment || "").toLowerCase().includes(q)
    );
  });

  return (
    <section className="claude-desktop-view" aria-label="Linux 桌面">
      <DesktopToolbar
        desktop={desktop}
        platform="Debian 13 · XFCE4"
        title="Linux 桌面"
        stopConfirmTitle="关闭 Linux 桌面？"
        zoom={zoom}
        setZoom={setZoom}
        onConfirm={onConfirm}
        onStop={() => runAction("stop")}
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
            ref={remoteRef}
            desktop
            apiPrefix="/linux-desktop"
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
              {desktop?.installed
                ? "Linux 完整桌面（XFCE4）"
                : "在 Cage 中启用 Linux 完整桌面"}
            </h2>
            <p>
              在隔离的 Debian 13 客机中运行完整 XFCE4 桌面环境，可自由安装并打开任意 Linux 图形应用（支持 APT、.deb、.AppImage 与 Synaptic 图形软件管理）。
            </p>
            <p className="desktop-note">
              桌面内所有应用与终端的网络流量仍强制经过 Cage 内置 Mihomo 代理链与 Fail-Closed 安全门禁，不会泄露宿主机真实网络与本地文件。
            </p>
            <div className="desktop-actions">
              {desktop && (
                <button
                  className="primary"
                  disabled={busy || !status.vm_running}
                  onClick={() => runAction(desktop.installed ? "start" : "install")}
                >
                  {desktop.installed ? <Play size={16} /> : <Download size={16} />}
                  {desktop.installed ? "启动 Linux 桌面" : "安装完整 Linux 桌面"}
                </button>
              )}
              {desktop?.installed && (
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
              <h3>桌面应用安装与管理</h3>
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
                      输入 Debian 13 ARM64 软件源中的任意包名（多个包名用空格分隔），全程经客机代理安装。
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
                      填写客机内绝对路径或 https:// 下载地址（将通过 Cage 代理在客机内下载）；AppImage 会自动注册到桌面启动菜单。
                    </p>
                    <form
                      onSubmit={handleInstallCustom}
                      style={{ display: "flex", flexDirection: "column", gap: 8 }}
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
                        {appsLoading ? "正在读取应用列表…" : "暂无匹配的桌面应用。"}
                      </p>
                    )}
                  </div>
                </>
              )}
            </div>
          </aside>
        </div>
      )}
    </section>
  );
}
