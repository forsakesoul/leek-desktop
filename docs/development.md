# 开发说明

## 开发

```sh
go tool mygo dev       # 开发运行
go vet ./... && go test -race ./...
```

应用本体在 `internal/app`，根目录的 `main.go` 只调用它。界面上的文字和颜色都来自 `internal/look`，换伪装只改这一层。显示名是 Probelet，文件名仍是 Pulse，原因见[发布](release.md#名字)。

## 账号联调

正式服务还没上线，`internal/app/account.go` 里 `accountIssuer` 为空，正式构建没有账号入口。上线时把这一行改成 `"https://comments.forsakesoul.cc"`。

联调只能用 smoke 构建，认两个环境变量，正式构建不读：

- `LEEK_ISSUER=http://127.0.0.1:<端口>`：本机起的账号服务，其他写法忽略。
- `LEEK_BROWSER=<程序>`：代替浏览器，登录地址是它唯一的参数。

```sh
go build -tags smoke -o /tmp/pulse .
LEEK_ISSUER=http://127.0.0.1:4100 /tmp/pulse -data /tmp/pulse-data
```

钥匙串是真的，按服务地址分条。试完在应用里点“退出登录”。

自选同步用同一套变量：本机账号服务要认 scope `watchlist` 并提供 `/oidc/sync/watchlist`。试双设备要两台机器或两个系统用户：登录按系统用户和服务地址存，换数据目录仍是同一个登录。同步状态在各自数据目录的 `sync.json`，删掉它等于这台电脑从没开过同步。

不连服务的界面和行为检查在 `internal/app/sync_view_test.go`，用 `internal/syncfake` 当服务端。

## 打包

对外发布按 [发布](release.md) 走 `scripts/release.sh`，它出三个平台的下载 zip 和更新文件。版本号在 `mygo.json`，包名不带版本号。`LICENSE` 和 `THIRD_PARTY_NOTICES.md` 由 `mygo.json` 的 `resources` 放进包里；依赖有变化时同步后者。

只想在本机出一个试用包（ad-hoc 签名，Windows 不签名）：

```sh
go tool mygo build -platform darwin/arm64 -skip-dmg -o build/arm64
go tool mygo build -platform windows/amd64 -skip-installer -o build/windows
```

## 自动检查

`.github/workflows/check.yml` 在 macOS 和 Windows 上跑 `go vet` 和 `go test -race`（`internal/syncer` 的测试分四个进程同时跑，`TestInterleaved*` 占三个、其余一个，否则 Windows 上会超过单个测试程序的 10 分钟上限；本机直接 `go test -race ./...` 即可），并在 Windows 上启动冒烟版，用 `.github/shots.sh` 截主窗口、小面板、浮窗和设置页，作为 artifact `windows-screenshots` 上传。

## 自动化驱动

从外部驱动真实应用（环境变量见 `internal/app/smoke.go`）：

```sh
go build -tags smoke -o /tmp/pulse .
MYGO_AUTOMATION=/tmp/pulse.sock /tmp/pulse -data /tmp/pulse-data
go install github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
mygo-automation open --socket /tmp/pulse.sock
```
