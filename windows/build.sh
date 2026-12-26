#!/bin/bash
# Builds "DBNC All In One.exe" with Go 1.26 or newer, on Linux, macOS or Windows (Git Bash).
# randomx.dll is the one from the Dabn Coin 1.0.5 release for Windows (its SHA256SUMS.txt lists it). Its
# source is src/randomx in the Dabn Coin repository, and .github/workflows/windows.yml there builds it.
set -e; cd "$(dirname "$0")"; V=1.0.5
go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui -X main.Version=$V" -o "DBNC All In One.exe" .

# The installer: give the folder with dabncoind.exe from the Dabn Coin release (its Program\daemon folder).
# It needs NSIS 3 (makensis).
if [ -n "$1" ]; then
  S=dist/stage; rm -rf $S; mkdir -p $S/node; cp "$1/dabncoind.exe" $S/node/; cp "DBNC All In One.exe" setup/licenses.txt $S/
  makensis -V2 -INPUTCHARSET UTF8 "-DVERSION=$V" "-DSTAGE=$PWD/$S" setup/setup.nsi
fi
