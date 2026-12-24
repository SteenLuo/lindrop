# 邻传 Android

原生 Android 客户端，Android 10（API 29）及以上可以安装。电脑端使用邻传 0.7.16。两端在可互通的局域网内，电脑端打开后，手机可以扫码连接或填写电脑地址和六位码。

[下载 Android APK](https://github.com/SteenLuo/lindrop/releases/tag/android-v1.0.0)

- 连接电脑 A 后，选择 A 或 A 能连接的电脑作为收发对象。
- 点「＋ 文件」从系统选择一份或多份文件。电脑确认接收后，App 分块上传。暂停后可对同一目标重新选择相同文件继续上传。发送前会读取文件以计算电脑端接口所需的校验值。
- 点收到的文件卡片上的「保存到手机」，文件进入系统下载目录的「邻传」子目录。电脑发来的文件夹或多文件任务保存为 ZIP。下载中断后重新点保存。
- 可以发文字、点开收到的文字并复制。发送和保存时请保持 App 在前台。

App 使用与电脑网页一致的局域网接口。二维码相机权限只在扫码时申请，可以改用手动连接。电脑可以轮换作为入口，连接期间当前入口需要在线。

## 构建

在 Windows 安装 JDK 17 或更新版、Android SDK Platform 35 和 Build Tools 35.0.0。用自己的签名密钥，口令通过环境变量 `LINDROP_ANDROID_STORE_PASSWORD` 提供：

```powershell
.\build.ps1 -Sdk C:\Android\Sdk -Java C:\Java\jdk -Keystore C:\Keys\lindrop.p12
```

签名密钥中默认使用 `lindrop` 别名，可用 `-KeyAlias` 指定。脚本验证依赖文件和 APK 签名，输出到 `build/LinDrop-Android-1.0.0.apk`，可通过 `-Output` 调整。ZXing Core 3.5.3 用于离线扫码，授权随 APK 提供。发布更新需继续使用同一签名密钥。
