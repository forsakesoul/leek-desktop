#!/bin/bash
# Rehearses updating on this Mac with a made-up app, keys made for the run and
# a feed on 127.0.0.1: rehearse-update.sh ~/Applications|/Applications
# PULSE_SIGN_IDENTITY must be a Developer ID identity: an ad-hoc signature
# says nothing of the permissions macOS asks for.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
dest=${1:?usage: rehearse-update.sh directory}
[ "$dest" = /Applications ] || [ "$dest" = "$HOME/Applications" ] || { echo "not an Applications directory: $dest" >&2; exit 2; }
: "${PULSE_SIGN_IDENTITY:?set it to a Developer ID Application identity}"
unset PULSE_NOTARY_PROFILE

name=PulseRehearsal id=dev.pulse.rehearsal
app=$dest/$name.app
ro=$HOME/Applications/$name-ro
away=$HOME/Downloads/$name.app
data="$HOME/Library/Application Support/$name"
# Nothing of an earlier run or of anyone else's is written over.
for p in "$app" "$dest/.$name.app.previous" "$ro" "$away" "$data"; do
	[ ! -e "$p" ] || { echo "already there, stopping: $p" >&2; exit 2; }
done

work=$(mktemp -d /tmp/pulse-rehearsal.XXXXXX)
server= installed=
say() { printf '%s\n' "$*"; }
fail() { say "FAIL $*"; say "--- log"; cat "$work/log" 2>/dev/null || true; exit 1; }
cleanup() {
	set +e
	if [ -n "$installed" ] && [ -d "$app" ]; then
		pkill -f "$app/Contents/MacOS/" 2>/dev/null; sleep 1
		send login-off; open -g "$app"; wait_for 'login=false' 20 && say "login item off"
		send quit; sleep 2
	fi
	pkill -f "$name.app/Contents/MacOS/" 2>/dev/null
	[ -n "$server" ] && kill "$server" 2>/dev/null
	[ -d "$ro" ] && chmod u+w "$ro"
	for p in "$app" "$dest/.$name.app.previous" "$ro" "$away" "$data" "$HOME/Library/Caches/$name" "$HOME/Library/Caches/$id" "$work"; do
		if [ -e "$p" ]; then rm -rf "$p" && say "removed $p"; fi
	done
	defaults delete "$id" >/dev/null 2>&1 && say "removed preferences $id"
}
trap cleanup EXIT

send() { printf '%s' "$1" >"$work/cmd.tmp" && mv "$work/cmd.tmp" "$work/cmd"; }
# wait_for pattern seconds: among the lines logged since the last mark.
seen=0
mark() { seen=$(wc -l <"$work/log" 2>/dev/null || echo 0); }
wait_for() {
	for _ in $(seq $(($2 * 5))); do
		tail -n +$((seen + 1)) "$work/log" 2>/dev/null | grep -q -- "$1" && return 0
		sleep 0.2
	done
	return 1
}
gone() { for _ in $(seq 100); do pgrep -f "$app/Contents/MacOS/" >/dev/null || return 0; sleep 0.2; done; return 1; }
installed_version() { plutil -extract CFBundleShortVersionString raw -o - "$app/Contents/Info.plist"; }

mkdir -p "$work/src/internal" "$work/feed" "$work/out"
touch "$work/log"
cp "$repo/go.mod" "$repo/go.sum" "$work/src/"
cp -R "$repo/internal/updates" "$work/src/internal/"
cat >"$work/src/main.go" <<'GO'
// The app of rehearse-update.sh: it does what a file asks and logs it.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"

	"leek-desktop/internal/updates"
)

var work, crash string

func say(format string, args ...any) {
	f, err := os.OpenFile(filepath.Join(work, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", args...)
}

func main() {
	log.SetOutput(logWriter{})
	mygo.App.SetName("PulseRehearsal")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() { go run() })
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

type logWriter struct{}

func (logWriter) Write(p []byte) (int, error) { say("log %s", p); return len(p), nil }

func run() {
	version := mygo.App.Version()
	if crash != "" {
		say("start version=%s crashing", version)
		os.Exit(3)
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		say("no data directory: %v", err)
		return
	}
	os.MkdirAll(dir, 0o700)
	kept := "kept"
	if _, err := os.Stat(filepath.Join(dir, "data")); err != nil {
		kept = "new"
		os.WriteFile(filepath.Join(dir, "data"), []byte("x"), 0o600)
	}
	var record updates.Record
	b, _ := os.ReadFile(filepath.Join(dir, "update.json"))
	json.Unmarshal(b, &record)
	save := func() {
		b, _ := json.Marshal(record)
		os.WriteFile(filepath.Join(dir, "update.json"), b, 0o600)
	}
	exe, _ := os.Executable()
	place := updates.Where(exe, updates.Writable)
	undone := mygo.Updater.RolledBack()
	result := updates.Outcome(record, version, undone)
	record.Installing = ""
	save()
	say("start version=%s data=%s place=%d result=%d undone=%q state=%d login=%v",
		version, kept, place, result, undone, updates.AtStart(place, result), mygo.App.OpenAtLogin())
	time.Sleep(3 * time.Second)
	mygo.Updater.ConfirmStart()
	for ; ; time.Sleep(200 * time.Millisecond) {
		cmd, err := os.ReadFile(filepath.Join(work, "cmd"))
		if err != nil {
			continue
		}
		os.Remove(filepath.Join(work, "cmd"))
		switch string(cmd) {
		case "quit":
			mygo.App.Quit()
		case "login-on", "login-off":
			err := mygo.App.SetOpenAtLogin(string(cmd) == "login-on")
			say("login=%v err=%v", mygo.App.OpenAtLogin(), err)
		default: // check, relaunch, later, cancel
			if place != updates.Fine {
				say("not checking: place=%d", place)
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), updates.Timeout)
			up, err := mygo.Updater.Check(ctx)
			found := ""
			if up != nil {
				found = up.Version
			}
			say("checked found=%q err=%v state=%d", found, err, updates.AfterCheck(updates.Idle, found, err, true))
			if up != nil && string(cmd) != "check" {
				err = up.Install(ctx, func(int64, int64) {
					if string(cmd) == "cancel" {
						cancel()
					}
				})
				say("install %s err=%v", up.Version, err)
				if err == nil {
					record.Installing = up.Version
					save()
					if string(cmd) == "relaunch" {
						mygo.App.Relaunch()
					}
					if string(cmd) == "later" {
						mygo.App.Quit()
					}
				}
			}
			cancel()
		}
	}
}
GO

(cd "$work/src" && go tool mygo keygen -o "$work/keys" >/dev/null)
port=$(python3 -I -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
python3 -I -m http.server "$port" --bind 127.0.0.1 --directory "$work/feed" >"$work/server.log" 2>&1 &
server=$!
feed=http://127.0.0.1:$port
arch=$(go env GOARCH)

# build version [crash]: each in its own copy, as they run side by side.
build() {
	local src="$work/src-$1"
	cp -R "$work/src" "$src"
	cat >"$src/mygo.json" <<JSON
{"name": "$name", "identifier": "$id", "version": "$1", "out": "build",
 "macos": {"signCommand": "'$repo/scripts/sign-macos.sh' %1"},
 "updates": {"publicKey": "$(cat "$work/keys/mygo-update.pub")", "url": "https://rehearsal.invalid", "deltas": 0}}
JSON
	(cd "$src" && MYGO_UPDATER_PRIVATE_KEY="$(cat "$work/keys/mygo-update.key")" \
		MYGO_LDFLAGS="-X github.com/egoist/mygo.packageUpdateFeed=$feed/update-darwin-$arch.json -X main.work=$work -X main.crash=${2:-}" \
		go tool mygo build -platform "darwin/$arch" -skip-dmg -o "$work/out/$1" >"$work/build-$1.log" 2>&1) || { cat "$work/build-$1.log"; exit 1; }
}
# publish version: makes it the latest of the feed.
publish() {
	local manifest archive
	manifest=$(find "$work/out/$1" -name "update-darwin-$arch.json")
	archive=$(find "$work/out/$1" -name '*.tar.gz')
	rm -f "$work/feed"/*
	cp "$archive" "$work/feed/$1.tar.gz"
	python3 -I -c 'import json,sys
m=json.load(open(sys.argv[1])); m["url"]=sys.argv[3]; json.dump(m,open(sys.argv[2],"w"))' \
		"$manifest" "$work/feed/update-darwin-$arch.json" "$feed/$1.tar.gz"
}
built() { find "$work/out/$1" -name "$name.app" -type d | head -1; }

for v in 9.0.0 9.0.1 9.0.2 9.0.4 9.0.5; do build $v & done
build 9.0.3 1 &
for job in $(jobs -p); do [ "$job" = "$server" ] || wait "$job"; done

say "== install 9.0.0 in $dest"
ditto "$(built 9.0.0)" "$app"
installed=1
codesign -dv "$app" 2>&1 | grep -E '^(TeamIdentifier|Signature|CodeDirectory)' | sed 's/TeamIdentifier=.*/TeamIdentifier set/'
mark; open -g "$app"; wait_for 'start version=9.0.0' 30 || fail "did not start"
tail -1 "$work/log"
mark; send login-on; wait_for 'login=' 10; tail -1 "$work/log"

say "== permission and quit-without-restart: 9.0.0 -> 9.0.1"
publish 9.0.1; mark; send later
wait_for 'install 9.0.1 err=<nil>' 60 || fail "install"
gone || fail "did not quit"
for _ in $(seq 50); do [ "$(installed_version)" = 9.0.1 ] && break; sleep 0.2; done
[ "$(installed_version)" = 9.0.1 ] || fail "BLOCKED: the bundle was not replaced after quitting"
sleep 2; ! pgrep -f "$app/Contents/MacOS/" >/dev/null || fail "restarted by itself"
mark; open -g "$app"; wait_for 'start version=9.0.1' 30 || fail "next start"
tail -1 "$work/log"; say "PASS replaced after quit, not restarted by itself"

say "== relaunch: 9.0.1 -> 9.0.2"
publish 9.0.2; sleep 1; mark; send relaunch
wait_for 'start version=9.0.2' 60 || fail "relaunch"
tail -1 "$work/log"; say "PASS relaunched"

say "== crashes at start: 9.0.2 -> 9.0.3"
publish 9.0.3; sleep 1; mark; send relaunch
wait_for 'start version=9.0.3 crashing' 60 || fail "9.0.3 did not start"
gone || fail "9.0.3 still runs"
say "on disk before reopening: $(installed_version)"
mark; open -g "$app"
wait_for 'start version=9.0.2.*undone="9.0.3"' 60 || fail "not rolled back"
tail -1 "$work/log"
sleep 4; mark; send check; wait_for 'checked' 30; tail -1 "$work/log"
grep 'checked' "$work/log" | tail -1 | grep -q 'found="" err=<nil>' || fail "9.0.3 offered again"
say "PASS rolled back and not offered again"

say "== the next fix: 9.0.2 -> 9.0.4"
publish 9.0.4; mark; send relaunch
wait_for 'start version=9.0.4' 60 || fail "9.0.4"
tail -1 "$work/log"; say "PASS"
sleep 4

say "== refused: changed archive, changed manifest, cut download, cancel"
refuse() { # label command
	mark; send "$2"; wait_for 'install 9.0.5 err=' 60 || fail "$1: nothing"
	tail -n +$((seen + 1)) "$work/log" | grep 'install 9.0.5' | sed "s/^/$1: /"
	! tail -n +$((seen + 1)) "$work/log" | grep -q 'install 9.0.5 err=<nil>' || fail "$1: installed"
	[ "$(installed_version)" = 9.0.4 ] || fail "$1: app changed"
	codesign --verify --strict "$app" || fail "$1: signature broken"
}
publish 9.0.5
python3 -I -c 'import sys
p=sys.argv[1]; b=bytearray(open(p,"rb").read()); b[len(b)//2]^=1; open(p,"wb").write(b)' "$work/feed/9.0.5.tar.gz"
refuse "changed archive" later
publish 9.0.5
sed -i '' 's/"signature2": *"\(.\)/"signature2": "A\1/' "$work/feed/update-darwin-$arch.json"
refuse "changed manifest" later
publish 9.0.5
head -c 100000 "$work/feed/9.0.5.tar.gz" >"$work/cut" && cp "$work/cut" "$work/feed/9.0.5.tar.gz"
refuse "cut download" later
publish 9.0.5
refuse "cancel" cancel
say "PASS all refused, app unchanged"
say "== retry after those"
mark; send relaunch; wait_for 'start version=9.0.5' 60 || fail "retry"
tail -1 "$work/log"; say "PASS"
sleep 4; mark; send quit; gone || fail "quit"

say "== places"
ditto "$(built 9.0.0)" "$away"
mark; open -g -n "$away"; wait_for 'start version=9.0.0' 30 || fail "downloads"
tail -1 "$work/log"; sleep 4; mark; send check; wait_for 'not checking' 10; tail -1 "$work/log"
send quit; sleep 2
mkdir -p "$ro"; ditto "$(built 9.0.0)" "$ro/$name.app"; chmod u-w "$ro"
mark; open -g -n "$ro/$name.app"; wait_for 'start version=9.0.0' 30 || fail "read only"
tail -1 "$work/log"; sleep 4; send quit; sleep 2

say "== log of macOS privacy checks naming the app"
/usr/bin/log show --last 5m --style compact --predicate "process == \"tccd\" AND eventMessage CONTAINS \"$id\"" 2>/dev/null |
	grep -oE 'kTCCService[A-Za-z]+' | sort | uniq -c || say "none"
say "DONE"
