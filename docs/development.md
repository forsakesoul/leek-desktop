# 开发说明

## 开发

```sh
go tool mygo dev       # 开发运行
go vet ./... && go test -race ./...
```

界面上的文字和颜色都来自 `internal/look`，换伪装只改这一层。

## 打包

分架构出包，每个只含一份程序；只做 ad-hoc 签名。版本号在 `mygo.json`，包名不带版本号。`LICENSE` 和 `THIRD_PARTY_NOTICES.md` 由 `mygo.json` 的 `resources` 放进 `Pulse.app/Contents/Resources`；依赖有变化时同步后者。

```sh
for pair in arm64:apple-silicon amd64:intel; do
  arch=${pair%:*}
  go tool mygo build -platform darwin/$arch -sign - -skip-notarize -skip-dmg -o build/$arch
  ditto -c -k --norsrc --noextattr --keepParent "$(find build/$arch -name Pulse.app)" build/Pulse-macos-${pair#*:}.zip
done
```

## 打包 Windows

只出 64 位 x86 一个包，不签名，不做安装程序。可以在 Mac 上交叉编译。

```sh
go tool mygo build -platform windows/amd64 -skip-installer -o build/windows
rm -rf build/Pulse build/Pulse-windows-x64.zip
cp -R build/windows/windows-amd64 build/Pulse
(cd build && zip -qrX Pulse-windows-x64.zip Pulse)
```

## 自动检查

`.github/workflows/check.yml` 在 macOS 和 Windows 上跑 `go vet` 和 `go test -race`，并在 Windows 上启动冒烟版，用 `.github/shots.sh` 截主窗口、小面板、浮窗和设置页，作为 artifact `windows-screenshots` 上传。

## 自动化驱动

从外部驱动真实应用（环境变量见 `smoke.go`）：

```sh
go build -tags smoke -o /tmp/pulse .
MYGO_AUTOMATION=/tmp/pulse.sock /tmp/pulse -data /tmp/pulse-data
go install github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
mygo-automation open --socket /tmp/pulse.sock
```
