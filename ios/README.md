# 邻传 iOS 1.0.0

iPhone 和 iPad 需要 iOS 或 iPadOS 17 及以上。本版从 Windows 0.7.18 / Android 1.1.1 的定版提交 `7abd4d7` 分出，复用该版 Go 节点和设备协议。iPhone 会保存自己的设备身份和名字。能直连的设备优先直连。

- 首次启动时，允许「局域网」权限。iPhone 和 iPad 之间可通过 Bonjour 自动发现。开启 Apple 的 Multicast Networking 能力后，也可用现有 Windows 和 Android 版本的 UDP 广播发现设备。
- 普通签名也可通过「输入 IP」连接电脑或安卓。填对方客户端显示的局域网地址和端口。连上后可互传文件和文字，直连的设备在另一台电脑下线后仍可传输。
- 对话中可以直接读、选中和复制文字。从「文件」App 选择一个或多个文件、文件夹，可接收或拒绝传输。收到的文件位于「文件」→「我的 iPhone」→「邻传」→「收到的文件」。
- 传输时让邻传保持前台。iOS 可在锁屏或切到其他 App 后挂起本应用，重新打开后可继续未完成的任务。

## 在 Mac 构建

使用带 `Native/iphoneos` 的 Xcode 工程包时，解压后可以直接打开 `LinDrop.xcodeproj` 进行真机签名。

需要 Xcode 16 或更新版本、Go 1.25 和 [XcodeGen](https://github.com/yonaskolb/XcodeGen)。在项目根目录执行：

```sh
bash ios/prepare.sh iphoneos
open ios/LinDrop.xcodeproj
```

在 Xcode 中为 `LinDrop` target 选自己的 Apple 签名团队和可用的 Bundle ID，选中连接的 iPhone 后运行。通过 TestFlight 分发需要 Apple Developer Program、App Store Connect 中对应的 App 和签名配置。若 Apple 已向团队授予 Multicast Networking 能力，可将 `CODE_SIGN_ENTITLEMENTS` 设为 `Broadcast.entitlements`，并使用包含该权限的描述文件。

使用模拟器时，执行 `bash ios/prepare.sh iphonesimulator`，再在 Xcode 里选 iPhone 模拟器。GitHub 的 `iOS build` 工作流构建真机目标和模拟器，并通过隔离的 Go 节点检验直连文字与文件传输。工作流输出的未签名真机 `.app` 需要 Apple 签名才能安装到 iPhone。
