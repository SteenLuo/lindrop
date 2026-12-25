param(
    [Parameter(Mandatory)][string]$Sdk,
    [Parameter(Mandatory)][string]$Java,
    [Parameter(Mandatory)][string]$Keystore,
    [Parameter(Mandatory)][string]$Go,
    [Parameter(Mandatory)][string]$Ndk,
    [string]$KeyAlias = 'lindrop',
    [string]$Output = (Join-Path $PSScriptRoot 'build/LinDrop-Android-1.1.1.apk')
)
$ErrorActionPreference = 'Stop'
if (!$env:LINDROP_ANDROID_STORE_PASSWORD) { throw 'Set LINDROP_ANDROID_STORE_PASSWORD for apksigner.' }
$javac = Join-Path $Java 'bin/javac.exe'
$jar = Join-Path $Java 'bin/jar.exe'
$android = Join-Path $Sdk 'platforms/android-35/android.jar'
$tools = Join-Path $Sdk 'build-tools/35.0.0'
if (!(Test-Path (Join-Path $tools 'aapt2.exe'))) {
    $tools = Join-Path $Sdk 'build-tools/android-15'
}
foreach ($required in @($javac, $jar, $android, (Join-Path $tools 'aapt2.exe'), $Keystore)) {
    if (!(Test-Path -LiteralPath $required -PathType Leaf)) { throw "Missing build input: $required" }
}
$deps = New-Item -ItemType Directory -Force (Join-Path $PSScriptRoot 'build/deps')
$zxing = Join-Path $deps.FullName 'core-3.5.3.jar'
$hash = '8D8064C1636FDAEF7189DD9055C7D59950A8940A12F2293956446EC3C109FD82'
if (!(Test-Path -LiteralPath $zxing)) {
    Invoke-WebRequest -UseBasicParsing -Uri 'https://repo.maven.apache.org/maven2/com/google/zxing/core/3.5.3/core-3.5.3.jar' -OutFile $zxing
}
if ((Get-FileHash -LiteralPath $zxing -Algorithm SHA256).Hash -ne $hash) { throw 'ZXing checksum mismatch.' }
function Invoke-BuildCommand($tool, $arguments) {
    & $tool @arguments
    if ($LASTEXITCODE -ne 0) { throw "$tool failed with code $LASTEXITCODE" }
}
# aapt2 for Windows can fail to open resources under a non-ASCII project path.
$tempRoot = (Get-Item -LiteralPath ([IO.Path]::GetTempPath())).FullName
$stage = New-Item -ItemType Directory (Join-Path $tempRoot ('lindrop-android-' + [guid]::NewGuid().ToString('N')))
try {
    foreach ($dir in @('src', 'res', 'assets')) {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot $dir) -Destination $stage.FullName -Recurse
    }
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'AndroidManifest.xml'),$zxing -Destination $stage.FullName
    $zxing = Join-Path $stage.FullName 'core-3.5.3.jar'
    $classes = New-Item -ItemType Directory (Join-Path $stage.FullName 'classes')
    $dex = New-Item -ItemType Directory (Join-Path $stage.FullName 'dex')
    $resources = Join-Path $stage.FullName 'res.zip'
    $unsigned = Join-Path $stage.FullName 'unsigned.apk'
    $aligned = Join-Path $stage.FullName 'aligned.apk'
    $signed = Join-Path $stage.FullName 'signed.apk'
    $code = Join-Path $stage.FullName 'classes.jar'
    $manifest = Join-Path $stage.FullName 'AndroidManifest.xml'
    $javaSource = Join-Path $stage.FullName 'src'
    $env:JAVA_HOME = $Java
    Invoke-BuildCommand (Join-Path $tools 'aapt2.exe') @('compile', '--dir', (Join-Path $stage.FullName 'res'), '-o', $resources)
    Invoke-BuildCommand (Join-Path $tools 'aapt2.exe') @('link', '-I', $android, '--manifest', $manifest, '-A', (Join-Path $stage.FullName 'assets'), '--java', $javaSource, '-o', $unsigned, $resources)
    $source = @(Get-ChildItem -File -Recurse $javaSource -Filter '*.java' | ForEach-Object FullName)
    Invoke-BuildCommand $javac (@('-encoding', 'UTF-8', '--release', '8', '-classpath', "$android;$zxing", '-d', $classes.FullName) + $source)
    Invoke-BuildCommand $jar @('cf', $code, '-C', $classes.FullName, '.')
    Invoke-BuildCommand (Join-Path $tools 'd8.bat') @('--release', '--lib', $android, '--min-api', '29', '--output', $dex.FullName, $code, $zxing)
    Invoke-BuildCommand $jar @('uf', $unsigned, '-C', $dex.FullName, 'classes.dex')
    $root = Split-Path -Parent $PSScriptRoot
    $clang = (Resolve-Path -LiteralPath (Join-Path $Ndk 'toolchains/llvm/prebuilt/windows-x86_64/bin/clang.exe')).Path
    $abis = @(
        @{ Abi='arm64-v8a'; Arch='arm64'; Target='aarch64-linux-android29' },
        @{ Abi='x86_64'; Arch='amd64'; Target='x86_64-linux-android29' },
        @{ Abi='armeabi-v7a'; Arch='arm'; Target='armv7a-linux-androideabi29' }
    )
    Push-Location -LiteralPath $root
    try {
        $env:GOOS = 'android'
        $env:CGO_ENABLED = '1'
        $env:GOARM = '7'
        foreach ($platform in $abis) {
            $dest = New-Item -ItemType Directory -Force (Join-Path $stage.FullName ('lib/' + $platform.Abi))
            $env:GOARCH = $platform.Arch
            $env:CC = '"' + $clang + '" --target=' + $platform.Target
            Invoke-BuildCommand $Go @('build', '-mod=vendor', '-trimpath', '-buildvcs=false', '-buildmode=c-shared',
                '-ldflags', '-s -w -extldflags=-Wl,-z,max-page-size=16384', '-o', (Join-Path $dest.FullName 'liblindrop.so'), '.')
            Invoke-BuildCommand $jar @('uf', $unsigned, '-C', $stage.FullName, ('lib/' + $platform.Abi + '/liblindrop.so'))
        }
    } finally {
        Pop-Location
        Remove-Item Env:GOOS,Env:GOARCH,Env:CGO_ENABLED,Env:GOARM,Env:CC -ErrorAction SilentlyContinue
    }
    Invoke-BuildCommand (Join-Path $tools 'zipalign.exe') @('-f', '4', $unsigned, $aligned)
    Invoke-BuildCommand (Join-Path $tools 'apksigner.bat') @('sign', '--ks', $Keystore, '--ks-key-alias', $KeyAlias, '--ks-pass', 'env:LINDROP_ANDROID_STORE_PASSWORD', '--v4-signing-enabled', 'false', '--out', $signed, $aligned)
    Invoke-BuildCommand (Join-Path $tools 'apksigner.bat') @('verify', '--verbose', '--print-certs', $signed)
    $outPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
    New-Item -ItemType Directory -Force (Split-Path -Parent $outPath) | Out-Null
    Copy-Item -LiteralPath $signed -Destination $outPath
    Get-FileHash -LiteralPath $outPath -Algorithm SHA256
} finally {
    $resolved = Get-Item -LiteralPath $stage.FullName
    if ($resolved.Parent.FullName -eq $tempRoot -and $resolved.Name -match '^lindrop-android-[a-f0-9]{32}$') {
        Remove-Item -LiteralPath $resolved.FullName -Recurse -Force
    }
}
