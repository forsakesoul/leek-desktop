# 发布

应用只看最新的 Release，所以每个 Release 都要带齐三个平台的更新清单，缺哪个，哪个平台就查不到更新。

## 一次性配置

`mygo.json` 里要有 `macos.signCommand`（`scripts/sign-macos.sh %1`）和 `updates`（公钥、GitHub 仓库、`deltas: 0`）。不要设 `tagPrefix`，不要发预发布版。`identifier` 不能再改，改了旧版会拒绝更新。

应用的公证写在签名脚本里（mygo 自带的公证只在它生成 DMG 时做，这里跳过了）。手动下载的 DMG 由 `release.sh` 用 `hdiutil` 从更新包解出的应用生成，再单独签名、公证、钉票据。

手动下载的文件名带版本号，里面的 `Pulse.app` 和 Windows 的 `Pulse` 文件夹不带：应用内更新原地换内容，带版本号的名字更新后就对不上了，手动装的新版还会和旧版并存成好几份。

## 名字

应用叫 Probelet，磁盘上和协议里仍叫 Pulse。下载文件名和 DMG 卷名用新名；下面这些不改：

| 不改 | 改了会怎样 |
|---|---|
| `mygo.json` 的 `name`、`Pulse.app`、可执行文件 | 旧版更新时把新包挪回旧路径，Mac 上文件名仍是 Pulse；手动装新包会和旧的并存 |
| Windows 的 `Pulse` 文件夹和 `Pulse.exe` | 旧版换完文件后启动的仍是 `Pulse.exe`，等于一直更新不成 |
| `identifier`、更新公钥、tar.gz 和 `update-*.json` 的名字 | 旧版不接受或找不到更新 |
| 数据目录 `pulse/` | 旧数据读不到 |
| 单实例锁和退回记录用的名字（`internal/app/app.go` 的 `claim`） | 新旧两版能同时开；启动失败退回后，旧版读不到记录，会再次提供坏版本 |

Mac 靠 `LSHasLocalizedDisplayName` 和 `resources/darwin/*.lproj/InfoPlist.strings` 显示新名，Windows 靠 `windows.displayName`。

## 步骤

1. 改版本号，提交并推到 main，等两个系统的 CI 通过。
2. 设好三个环境变量，只在这一次的终端里设，不写进 shell 配置：

   | 变量 | 内容 |
   |---|---|
   | `PULSE_UPDATE_KEY` | 更新私钥文件的路径 |
   | `PULSE_SIGN_IDENTITY` | Developer ID Application 签名身份 |
   | `PULSE_NOTARY_PROFILE` | notarytool 的钥匙串配置名 |

3. 运行 `scripts/release.sh <完整的提交 SHA>`。它从 GitHub 干净克隆，构建三个平台，从更新包解出应用，做成 Mac 的 DMG 和 Windows 的 zip，核对内容、签名、公证、架构、版本和清单，得到 9 个文件。任何一项不对就停下。
4. 按脚本最后给的命令建草稿 Release，标签必须是 `v<版本>`（下载地址写死在清单里）。
5. 9 个文件齐了再公开，设为最新。
6. 公开后在不登录的情况下下载三个 `update-*.json` 和各自的 `.tar.gz`，确认能取到。

不带密钥和身份的试跑：`scripts/release.sh --trial <SHA>`，产物不能发布。

改动了更新相关的代码或升级了 mygo 时，先跑演练：`PULSE_SIGN_IDENTITY=… scripts/rehearse-update.sh /Applications`。它用虚构的应用、临时密钥和本机更新源，结束时删掉自己建的东西；系统的后台项目记录里会留一条已停用的 PulseRehearsal。

## 更新私钥

- 只生成一次：`go tool mygo keygen -o <Pulse 专用的目录>`。必须指定目录，默认目录是所有应用共用的。不要加 `-force`。
- 备份两份：密码管理器一份，离线一份。生成后就用备份核对一次公钥。
- 不进仓库、CI 和日志。没有私钥时照常能构建，只是不出更新文件。

**丢了**：已安装的版本再也收不到更新。换一对钥匙，发新版，请用户手动下载一次。用户数据不受影响。

**泄露**：更新器只认这把钥匙，不核对 Apple 签名。拿到它又能改 Release 的人，可以在用户电脑上运行任意程序。立即从 Release 上删掉清单和更新包，换钥匙，通知用户手动下载。GitHub 账号要开两步验证。

## 撤下坏版本

把它从“最新”撤下（改回草稿，或把上一版设为最新），可以阻止继续扩散。已经更新的人只能等一个版本号更高的修复版，版本号不能重用。

启动就崩的版本，用户再打开一次会自动退回上一版，并且不再收到这个版本。能启动之后才出现的问题不会退回。
