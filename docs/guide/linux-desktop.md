---
title: Linux 完整桌面与多实例
description: 在 Cage 的 Debian 13 环境中启用原生 XFCE4 完整桌面、管理最多 12 个独立代理出口的强隔离桌面实例，以及安装和启动任意 Linux 桌面应用。
group: 日常工作
order: 7
keywords: Linux Desktop XFCE4 多实例 强隔离 独立代理 剪贴板 密钥环 apt deb AppImage
---

> 本能力属于 `feat/linux-desktop-v0.2.0` 扩展分支实现，面向在 Cage Debian 13 环境中运行通用 GUI 软件与多网络隔离桌面场景；上游官方发行版是否包含该入口请以官方 Release 说明为准。

## 默认共享 XFCE4 桌面

在侧栏进入 **Linux 桌面**，首次可一键安装原生 **XFCE4** 桌面环境（客机通过 `apt-get` 安装 `xfce4`、`xfce4-terminal`、`thunar`、`dbus-x11`、`x11-xserver-utils`、`xdg-utils` 等核心包，由 `cage-linux-desktop.service` 托管并通过 Unix Socket `/run/cage-linux-desktop/vnc.sock` 接入工作台）。

- **自动解锁内部密钥环**：启动桌面时，工作台将当前已解锁账号的桌面密钥经标准输入传递给客机启动脚本，自动解锁内部系统密钥环，应用保存的登录凭据重启后可继续使用。
- **`:79` 双向共享剪贴板**：工作台与默认 Linux 桌面（及各强隔离实例）支持双向共享剪贴板同步，并与 Claude Desktop 共享一致的显示缩放工具栏与窗口可见性节流逻辑。

## 多实例强隔离桌面与独立代理出口

除默认共享桌面外，工作台支持创建最多 **12 个**强隔离 Linux 桌面实例（实例名称上限 64 字符），满足多账号/多地区环境隔离需求：

- **独立代理出口绑定**：创建或编辑实例时，可为该实例指定独立的 `proxy_node_id`（来自当前 Cage 代理节点列表），工作台实时校验节点可用性并按实例注入对应时区、语言与网络隔离配置。
- **独立生命周期与画面管理**：每个实例拥有独立的启停、删除、显示缩放（`resize`）、VNC 凭据/连接、共享剪贴板与应用启动入口，切换实例时状态保存在工作台本地偏好（`cage-linux-desktop-active-instance`）中。

## 任意桌面应用管理

Linux 桌面内置应用管理抽屉，支持按需安装、卸载与直接拉起 GUI 应用：

- **安装方式（3 类）**：
  - `apt`：从 Debian 软件源安装标准包（按规范校验包名）或一键安装内置推荐应用；
  - `deb`：通过客机本地绝对路径或 `https://` 下载链接安装 `.deb` 安装包；
  - `appimage`：通过客机本地绝对路径或 `https://` 下载链接安装 `.AppImage` 应用并生成 `.desktop` 入口。
- **卸载方式**：支持卸载通过 `apt` 或 `appimage` 安装的应用（强隔离实例上的 `appimage` 支持按实例隔离卸载）。
- **启动入口**：自动枚举已安装的 `.desktop` 条目并支持搜索过滤，一键在当前默认桌面或指定隔离实例中拉起应用。

## 工作台 API 概览

| 类别 | 接口路径 | 用途 |
| :--- | :--- | :--- |
| 默认桌面 | `GET /api/linux-desktop`、`POST /api/linux-desktop/{install\|start\|stop}`、`POST /api/linux-desktop/resize` | 状态查询、安装/启停与分辨率同步 |
| 默认桌面 VNC | `GET /api/linux-desktop/vnc-credentials`、`GET /api/linux-desktop/vnc` | 获取 VNC 凭据并建立远程画面连接 |
| 应用管理 | `GET /api/linux-desktop/apps`、`POST /api/linux-desktop/apps/{install\|uninstall\|launch}` | 枚举、安装、卸载与启动桌面应用 |
| 多实例管理 | `GET/POST /api/linux-desktop/instances`、`PATCH/DELETE /api/linux-desktop/instances/{id}` | 列举、创建、修改代理绑定与删除实例 |
| 实例运行面 | `POST /api/linux-desktop/instances/{id}/{start\|stop\|resize}`、`GET .../vnc`、`GET .../clipboard`、`GET .../apps`、`POST .../apps/launch` | 实例级启停、VNC 画面、剪贴板与应用拉起 |

## 使用边界

- 默认桌面与全部实例共用当前 Cage 的 Debian 13 客体、内核及宿主侧 Cage 工作台；停止 Cage 会同时停止全部实例。文中的「强隔离」指实例会话和出口配置，不是独立 VM 级安全边界，也不提供单独的宿主账号或权限域。不要把不互信用户或需强隔离的账号放在同一 Cage 中。
- 剪贴板是工作台与客体之间的双向数据通道，切换实例不等于清空宿主剪贴板或阻止其内容进入另一会话。不要在共享剪贴板中复制密钥或其他敏感数据。
- VNC 可查看桌面并发送输入；只应把工作台、VNC 访问和宿主账号权限授予信任的人。每实例的代理出口配置不会把 VNC、剪贴板或共享客体变成独立的安全边界。不要将这些接口直接暴露在不受信网络上。
- 安装外部 `.deb` 或 `.AppImage` 仅接受 `https://` 链接或绝对路径；请确保来源可信，并留意客机磁盘与内存占用（若服务因内存不足退出，状态接口会标记 `failure_reason: "oom-kill"`）。
- 强隔离实例的独立出口依赖所绑定的代理节点处于可用状态；若节点在订阅更新后失效，需在实例编辑弹窗中重新选择可用节点。
