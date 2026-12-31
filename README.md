<div align="center">

<img src="resources/icon.png" alt="Probelet 图标" width="96">

# Probelet

**菜单栏（Windows 是托盘）看盘应用，可以一键伪装成服务监控**

**[下载最新版](https://github.com/forsakesoul/leek-desktop/releases/latest)**，在页面下方按系统选文件（文件名里带版本号）：

| 电脑 | 文件 |
|---|---|
| Mac，苹果芯片（M 系列） | `Probelet-<版本>-macos-apple-silicon.dmg` |
| Mac，Intel | `Probelet-<版本>-macos-intel.dmg` |
| Windows 64 位 | `Probelet-<版本>-windows-x64.zip` |

Mac 不知道选哪个：点左上角苹果菜单 →“关于本机”，写着 M 开头的是苹果芯片。

[安装](#安装) · [第一次使用](#第一次使用) · [文档](#文档)

</div>

<img src="docs/images/list.png" alt="主窗口：左侧分类，右边是自选列表和盈亏合计" width="100%">

点列表里的一只，右侧展开分时走势、当日行情和持仓：

<img src="docs/images/overview.png" alt="点开一只之后：列表右侧是带提醒线的分时图、当日行情和持仓" width="100%">

## 特性

<table>
<tr>
<td width="50%" valign="middle">

### 一键伪装

按 ⌃⌥M（Windows 是 Ctrl+Alt+M），名称换成别名（A 股、港股是拼音缩写，美股、基金和期货是普通服务名），价格写成毫秒，涨跌只写百分比、不上颜色，不显示持仓。Mac 上按住 ⌥ 临时看真实内容。

</td>
<td width="50%">

<img src="docs/images/disguise.png" alt="同一份列表：上面是看盘外观，下面是伪装成服务监控的外观" width="100%">

</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 菜单栏和小面板

Mac 在菜单栏标题显示一只股票；Windows 托盘不能直接显示价格文字，鼠标悬停图标时显示。左键点开小面板看自选（可以挑几只显示），点一行打开主窗口；右键出菜单。⌃⌥, 和 ⌃⌥. 换上一只、下一只。休市时可只留图标。

</td>
<td width="50%">

<img src="docs/images/panel.png" alt="小面板：自选的价格、涨跌幅和走势，以及今日盈亏" width="100%">

</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 浮窗

点小面板右上角的图钉，换成一个窄窄的浮窗，一直在最前面。⌃⌥P（Windows 是 Ctrl+Alt+P）显示或收起。不透明度 40%–100% 可调，鼠标停上去恢复清晰。伪装时只有别名和涨跌幅。

</td>
<td width="50%">

<img src="docs/images/float.png" alt="浮窗：左边是看盘外观，右边是伪装外观" width="100%">

</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 持仓盈亏与分时走势

填数量和成本价，就能看到今日和累计盈亏，汇总折算人民币；加仓时填数量和买入价，均价自动算。点一只展开详情看当天分时，图上有成本线和最近的提醒线，下面有成交额、换手率、市盈率和总市值。图和中间的列表都能收起。

</td>
<td width="50%">

<img src="docs/images/holdings.png" alt="详情栏：带提醒线的分时图，当日行情与成交额、市盈率等，持仓盈亏和两条提醒" width="100%">

</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 日线和周线

详情里切换分时、日线、周线。前复权蜡烛配 10、20、30、60、120 均线和成交量，鼠标停上去读开高低收和当天的量。伪装时只是一条延迟曲线。

</td>
<td width="50%">

<img src="docs/images/kline.png" alt="详情栏的日线图：蜡烛、五条均线、成交量，右侧是成本线和提醒线" width="100%">

</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 涨跌提醒

按价格或涨跌幅设条件，到了发系统通知。伪装时通知里没有名称、代码和数字。

</td>
<td width="50%">

<img src="docs/images/alert.png" alt="添加提醒：选价格或涨跌幅、涨到或跌到，填数值" width="100%">

</td>
</tr>
</table>

## 加密货币

侧栏的“加密货币”里点一下就能添加，美元价，全天更新，涨跌幅从每天 8 点（UTC 零点）起算。

<img src="docs/images/crypto.png" alt="加密货币分类：已添加的两个币，下面是点一下添加的其余币种" width="100%">

## 主题

蓝灰（默认）、石墨、纸墨、终端四套，各有浅色和深色，默认跟随系统。在设置里点一下就换。

<img src="docs/images/themes-light.png" alt="四套主题的浅色：蓝灰、石墨、纸墨、终端" width="100%">

<img src="docs/images/themes-dark.png" alt="四套主题的深色：蓝灰、石墨、纸墨、终端" width="100%">

### 其他能力

- **品种**：A 股（含指数、ETF、北交所）、港股、美股、国内和海外期货、场外基金、9 个加密货币（美元价，只有分时）
- **涨跌色**：红涨绿跌、绿涨红跌或不上色
- **大盘指数**：看盘时列表上方一行，跟着分类换，可在设置里关掉
- **换源**：新浪不通时自动换腾讯，界面显示当前数据源和时间
- **备份与恢复**：自选、持仓和提醒导出成一个文件，恢复前先预览，恢复后能撤回。文件没有加密，别发给别人
- **复盘**：看盘时按天写本机 Markdown，用自己的编辑器写；能按日期和标的查，详情和日线图上能回看。见[使用指南](docs/guide.md#复盘)
  （下个版本提供，0.0.9 还没有）
- **排序与置顶**：列表默认按涨跌幅从高到低，点表头换方向或回到手动顺序；置顶的排最前
- **导入**：从 VS Code 的韭菜盒子插件 `settings.json` 导入自选、持仓和提醒
- **日志**：只写在本机，设置里可导出
- **全部隐藏**：⌃⌥H（Windows 是 Ctrl+Alt+H）隐藏或恢复
- **开机自动启动**：默认关，在设置里打开

## 支持范围与限制

- 支持 macOS 13 及以上、Windows 10 / 11 64 位。
- Windows 托盘不能直接显示价格文字。
- Windows 版没有签名，首次运行会有 SmartScreen 提示。
- Windows 版只在 GitHub 的自动检查机上启动并截过图，没有在真机上验过：托盘、通知、快捷键、防截屏、浮窗、开机启动都未验证。
- 货币基金不计算盈亏；期货和指数不能录持仓。
- 电脑睡眠期间的分时走势会缺一段。
- 防截屏不保证有效，共享屏幕前请按 ⌃⌥H。
- Windows 版的浮窗只盖在其他窗口上面，不会出现在每个虚拟桌面。
- 市盈率、换手率和总市值取自腾讯，伪装时不显示。
- 公告只有沪深京 A 股个股有。看盘时打开 A 股详情，会向东方财富请求这只股票的公告，伪装时不请求；点标题会用浏览器访问其 PDF。
- 伪装只防旁人看屏幕，应用仍然直接访问行情接口。
- 行情可能延迟或中断，本应用不构成投资建议。

## 安装

文件名仍是 Pulse，应用显示为 Probelet。

**Mac**：按自己的芯片[下载](https://github.com/forsakesoul/leek-desktop/releases/latest) DMG，打开后把 `Pulse.app` 拖进“应用程序”，提示已有旧版时选“替换”，再从“应用程序”里打开。

发布包已签名并公证。自己构建的只有 ad-hoc 签名，拿到别的 Mac 上会被拦下：到“系统设置 → 隐私与安全性”，在页面下方点“仍要打开”。

**Windows**：下载 `Probelet-<版本>-windows-x64.zip`，解压出 `Pulse` 文件夹，放到任意位置，双击 `Pulse.exe`。出现 SmartScreen 提示时点“更多信息 → 仍要运行”。

**在应用里更新**：之后的新版在“设置 → 通用”里点“更新”，装好后点“重启”。0.0.1 没有这个功能，需要手动下载安装这一次。

## 第一次使用

1. 打开应用，会显示主窗口，是看盘外观，顶部提示怎么切换。之后每次自己点应用图标也会打开主窗口。
2. 在搜索框里输代码或名称，添加自选。
3. 关掉主窗口，之后从菜单栏（Windows 是托盘）图标进入。

第一次提醒触发时，系统会询问是否允许通知。

## 文档

| 文档 | 内容 |
|---|---|
| [使用指南](docs/guide.md) | 快捷键、导入、数据与卸载 |
| [开发](docs/development.md) | 运行、打包、自动化驱动 |
| [需求说明](docs/SPEC.md) | 行情规则和设计取舍 |

## 反馈

问题和建议请提到 [Issues](https://github.com/forsakesoul/leek-desktop/issues)。

## 许可证

Copyright (C) 2026 forsakesoul

以 GPL-3.0（SPDX：GPL-3.0-only）发布：可以使用、修改和再分发，分发修改版时须以同一许可证公开源码；不提供担保。全文见 [LICENSE](LICENSE)，程序里用到的第三方内容见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
