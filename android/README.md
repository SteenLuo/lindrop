# 邻传 Android

Android 10 及以上可以安装。打开 App 后，设备列表会自动显示同一局域网内的邻传电脑和安卓客户端。电脑端建议用 0.7.18。若广播发现不到目标，可在「更多」里扫码或输入目标地址。目标设备和手机有直接路径时，发送无需其他电脑在线。

[下载 Android APK](https://github.com/SteenLuo/lindrop/releases/tag/android-v1.1.1)

- 安卓节点可在后台继续传输，停止入口在 App 的「更多」菜单和系统通知里。
- 文字会在对话里自动显示。选文件可多选。手机收到文件后点「保存到下载」，可在系统下载目录的「邻传」子目录查看。电脑发来的文件夹或多文件任务导出为 ZIP。
- 「更多」里可以清空当前聊天。已保存文件与未结束任务会保留。
- 1.0.0 的入口凭证和聊天仍可从「旧版会话」进入。新的直连身份由 App 单独保存，聊天按设备之间的连接分别显示。

## 构建

Windows 主机需要 JDK 17 或更高版本、Android SDK Platform 35、Build Tools 35.0.0、NDK r28c 和 Go 1.25。编译时会从同一份 Go 源码构建 Android 原生节点。Windows 客户端仍可用原来的 Go 工具链构建。签名口令通过环境变量 `LINDROP_ANDROID_STORE_PASSWORD` 提供。

```powershell
.\build.ps1 -Sdk C:\Android\Sdk -Java C:\Java\jdk -Ndk C:\Android\ndk -Go C:\Go\bin\go.exe -Keystore C:\Keys\lindrop.p12
```

签名密钥中默认使用 `lindrop` 别名，可用 `-KeyAlias` 指定。输出默认为 `build/LinDrop-Android-1.1.1.apk`，可通过 `-Output` 调整。ZXing Core 3.5.3 用于离线扫码，授权随 APK 提供。后续 APK 更新使用同一签名密钥。
