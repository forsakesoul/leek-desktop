# 开发说明

## 开发

```sh
go tool mygo dev       # 开发运行
go vet ./... && go test -race ./...
```

应用本体在 `internal/app`，根目录的 `main.go` 只调用它。界面上的文字和颜色都来自 `internal/look`，换伪装只改这一层。显示名是 Probelet，文件名仍是 Pulse，原因见[发布](release.md#名字)。

## 打包

对外发布按 [发布](release.md) 走 `scripts/release.sh`，它出三个平台的下载 zip 和更新文件。版本号在 `mygo.json`，包名不带版本号。`LICENSE` 和 `THIRD_PARTY_NOTICES.md` 由 `mygo.json` 的 `resources` 放进包里；依赖有变化时同步后者。

只想在本机出一个试用包（ad-hoc 签名，Windows 不签名）：

```sh
go tool mygo build -platform darwin/arm64 -skip-dmg -o build/arm64
go tool mygo build -platform windows/amd64 -skip-installer -o build/windows
```

## 自动检查

`.github/workflows/check.yml` 在 macOS 和 Windows 上跑 `go vet` 和 `go test -race`，并在 Windows 上启动冒烟版，用 `.github/shots.sh` 截主窗口、小面板、浮窗和设置页，作为 artifact `windows-screenshots` 上传。

## 自动化驱动

从外部驱动真实应用（环境变量见 `internal/app/smoke.go`）：

```sh
go build -tags smoke -o /tmp/pulse .
MYGO_AUTOMATION=/tmp/pulse.sock /tmp/pulse -data /tmp/pulse-data
go install github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
mygo-automation open --socket /tmp/pulse.sock
```
