# DBNC All In One

A Dabn Coin (DBNC) node, wallet and miner in one simple app, for Windows and Android.

New to Dabn Coin? Start with the [website](https://dabn420.github.io/Dabn-Coin-DBNC-/). Want only a node on one PC and a wallet on another? The [separate programs](https://github.com/Dabn420/Dabn-Coin-DBNC-) are still there, and both kinds work on the same network.

> **Brand new.** 1.0.5 is the first version. Write down your 12 words, start with a small amount, and please [report any problem](../../issues).

## Install

Get the file for your PC or phone from the [newest release](../../releases/latest).

**Windows 10 or 11, 64-bit.** Run `DBNC-All-In-One-1.0.5-Windows-Setup.exe`. It installs only for you and doesn't ask for admin rights. The setup isn't signed with a paid certificate, so Windows may say "Windows protected your PC". Check the file's SHA-256 against `SHA256SUMS.txt` first, then choose More info, Run anyway.

**Android 9 or newer, 64-bit phones.** Open `DBNC-All-In-One-1.0.5-Android.apk` on the phone and allow the install.

## Use it

1. Open it. The node starts by itself and downloads the block chain.
2. Make a wallet. Write the 12 words on paper: they're the only backup, and whoever has them has the coins. The same words open the same wallet on a phone and on a PC.
3. Mine, if you want. You don't need to: a node and a wallet are enough.

| | Windows | Android |
|---|---|---|
| Node | yes, and it uses the classic wallet's block chain when it's there | yes, while the app is open, or always if you switch that on |
| Wallet with 12 words, PIN | yes | yes, with fingerprint, QR scanner and address book |
| Processor mining | yes | yes, with heat and charging limits |
| Graphics card mining | optional, NVIDIA only | no |

## About mining

Mining runs your PC or phone flat out for hours. It makes it hot, uses a lot of power, wears parts out faster and can permanently damage it. **You mine entirely at your own risk. Dabn Coin (DBNC) and its developers are not liable for any damage.** Every block pays 4.2 DBNC to one miner, so a slow PC or a phone can wait very long for a block. DBNC has no set price, and nobody promises that it will be worth anything.

On Windows:

- No mining program is in the setup. When you turn mining on, the app downloads [XMRig](https://github.com/xmrig/xmrig) 6.27.0 from its makers, and checks its fingerprint before it's unpacked and before every start. XMRig mines 1% of the time for its makers. Dabns Domain takes nothing.
- Windows Security and other antivirus programs often remove mining programs. The app never changes your antivirus settings. It tells you what happened, and the choice is yours.
- **NVIDIA graphics cards** are optional and still experimental. The app looks at your card and driver and downloads the matching [CUDA plugin](https://github.com/xmrig/xmrig-cuda) (12.9, 11.8 or 10.2). Dabn Coin is made for processors, so a card adds only a little and uses a lot of power.
- Fast mode is optional. It asks Windows for permission so XMRig can use large memory pages.

## Where your things are

- Windows block chain and wallets: the folder of the classic Dabn Coin wallet, normally `%LOCALAPPDATA%\DabnCoin`
- Windows settings: `%LOCALAPPDATA%\DBNC All In One`, encrypted for your Windows user
- Android: inside the app. Uninstalling it deletes the wallet, so have your 12 words first.

Uninstalling on Windows leaves the wallet, the settings and the block chain.

## Build it yourself

- Windows: `windows/build.sh`, with Go 1.26 or newer. Give it the folder with `dabncoind.exe` from the Dabn Coin release and it makes the setup too (needs NSIS 3).
- Android: put `libdabncoind.so` (built with `WALLET=1`) and `libdbncminer.so` from the [Dabn Coin repository](https://github.com/Dabn420/Dabn-Coin-DBNC-/tree/main/android) into `android/app/src/main/jniLibs/arm64-v8a/`, set `AIO_KEYSTORE` and `AIO_KEYSTORE_PASS`, then run `gradle :app:assembleRelease` in `android`.
- Tests: `go test ./...` in `windows`, `gradle :app:testReleaseUnitTest` in `android`.

MIT License. The parts from others are listed in `windows/setup/licenses.txt` and `android/LICENSES.txt`.
