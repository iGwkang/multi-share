// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:io';

import 'package:app_links/app_links.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:tray_manager/legacy.dart';
import 'package:wakelock_plus/wakelock_plus.dart';
import 'package:window_manager/legacy.dart';

/// 桌面端开机自启动真实状态。
class AutostartStatus {
  final bool enabled;
  final String backend;
  final String targetPath;
  final String detail;

  const AutostartStatus({
    required this.enabled,
    required this.backend,
    required this.targetPath,
    this.detail = '',
  });
}

/// 封装桌面与移动 5 端的原生系统集成（托盘保活、开机自启动、深链、前台服务、常亮锁与 Share Sheet）。
class PlatformService with WindowListener, TrayListener {
  static const MethodChannel _nativeChannel = MethodChannel('com.multishare/native');
  static const String _winRunKey = r'HKCU\Software\Microsoft\Windows\CurrentVersion\Run';
  static const String _winStartupApprovedKey =
      r'HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run';
  static const String _winRunValueName = 'multi-share';
  static const String _macLaunchAgentLabel = 'com.multishare.gui';

  final AppLinks _appLinks = AppLinks();
  StreamSubscription<Uri>? _linkSub;

  @visibleForTesting
  final Future<void> Function()? popUpTrayMenuOverride;
  @visibleForTesting
  final Future<void> Function()? destroyTrayOverride;
  @visibleForTesting
  final Future<void> Function()? hideWindowOverride;
  @visibleForTesting
  final Future<void> Function()? destroyWindowOverride;
  @visibleForTesting
  final Future<AutostartStatus> Function()? queryAutostartOverride;
  @visibleForTesting
  final Future<AutostartStatus> Function(bool enabled)? setAutostartOverride;
  final void Function(int code) _exitProcess;
  @visibleForTesting
  final bool? isDesktopOverride;
  @visibleForTesting
  final bool? isLinuxOverride;

  PlatformService({
    this.popUpTrayMenuOverride,
    this.destroyTrayOverride,
    this.hideWindowOverride,
    this.destroyWindowOverride,
    this.queryAutostartOverride,
    this.setAutostartOverride,
    void Function(int code)? exitProcess,
    this.isDesktopOverride,
    this.isLinuxOverride,
  }) : _exitProcess = exitProcess ?? exit;

  /// 桌面端点击主窗口关闭按钮时是否隐藏到系统托盘保活（false 时直接退出应用）。
  bool minimizeToTrayOnClose = true;

  VoidCallback? onShowWindow;
  VoidCallback? onWindowFocused;
  VoidCallback? onQuickShareClipboard;
  VoidCallback? onOpenLinkDialog;
  Future<void> Function()? onQuitApp;
  void Function(Uri uri)? onDeepLink;
  void Function(Map<String, dynamic> shared)? onSharedIntent;

  bool get isDesktop =>
      isDesktopOverride ??
      (!kIsWeb && (Platform.isWindows || Platform.isMacOS || Platform.isLinux));
  bool get _isLinux => isLinuxOverride ?? (!kIsWeb && Platform.isLinux);
  bool get isAndroid => !kIsWeb && Platform.isAndroid;
  bool get isIOS => !kIsWeb && Platform.isIOS;

  Future<void> init() async {
    if (isAndroid || isIOS) {
      _nativeChannel.setMethodCallHandler((call) async {
        if (call.method == 'onSharedIntent' && call.arguments is Map) {
          final raw = Map<String, dynamic>.from(call.arguments as Map);
          onSharedIntent?.call(raw);
        }
      });
    }
    if (isDesktop) {
      try {
        await windowManager.ensureInitialized();
        await windowManager.setTitle('multi-share');
        await windowManager.setMinimumSize(const Size(760, 540));
        await windowManager.setPreventClose(true);
        windowManager.addListener(this);
      } catch (_) {}
      try {
        trayManager.addListener(this);
        await _setupTrayMenu();
      } catch (_) {}
    }

    try {
      final initial = await _appLinks.getInitialLink();
      if (initial != null) {
        onDeepLink?.call(initial);
      }
      _linkSub = _appLinks.uriLinkStream.listen(
        (uri) => onDeepLink?.call(uri),
        onError: (_) {},
      );
    } catch (_) {}
  }

  Future<void> _setupTrayMenu() async {
    try {
      await trayManager.setIcon(
        Platform.isWindows ? 'assets/tray_icon.ico' : 'assets/tray_icon.png',
      );
    } catch (_) {
      if (Platform.isWindows) {
        try {
          await trayManager.setIcon('assets/tray_icon.png');
        } catch (_) {}
      }
    }
    try {
      if (Platform.isWindows || Platform.isMacOS) {
        await trayManager.setToolTip('multi-share');
      }
    } catch (_) {}
    final menu = Menu(
      items: [
        MenuItem(key: 'show', label: '显示主窗口'),
        MenuItem(key: 'clipboard', label: '快速分享剪贴板'),
        MenuItem(key: 'open_link', label: '打开分享链接'),
        MenuItem.separator(),
        MenuItem(key: 'quit', label: '退出 multi-share'),
      ],
    );
    await trayManager.setContextMenu(menu);
  }

  Future<void> _popUpTrayMenu() async {
    try {
      if (popUpTrayMenuOverride != null) {
        await popUpTrayMenuOverride!();
      } else {
        await trayManager.popUpContextMenu();
      }
    } catch (_) {}
  }

  Future<void> requestQuit() async {
    await onQuitApp?.call();
  }

  @override
  void onWindowClose() async {
    if (minimizeToTrayOnClose) {
      // 桌面端点击关闭默认隐藏至系统托盘保活做种
      try {
        if (hideWindowOverride != null) {
          await hideWindowOverride!();
        } else {
          await windowManager.hide();
        }
      } catch (_) {}
      return;
    }
    await requestQuit();
  }

  @override
  void onWindowFocus() {
    onWindowFocused?.call();
  }

  @override
  void onTrayIconMouseDown() {
    onShowWindow?.call();
  }

  @override
  void onTrayIconRightMouseDown() {
    // tray_manager 在 Windows / macOS 上不会自动弹出右键菜单，需在右键事件中主动弹出
    if (isDesktop && !_isLinux) {
      unawaited(_popUpTrayMenu());
    }
  }

  @override
  void onTrayMenuItemClick(MenuItem menuItem) {
    // 通过 Timer.run 延后执行，确保原生菜单回调栈完全返回后再销毁托盘或弹出窗口
    switch (menuItem.key) {
      case 'show':
        Timer.run(() => onShowWindow?.call());
        break;
      case 'clipboard':
        Timer.run(() {
          onShowWindow?.call();
          onQuickShareClipboard?.call();
        });
        break;
      case 'open_link':
        Timer.run(() {
          onShowWindow?.call();
          onOpenLinkDialog?.call();
        });
        break;
      case 'quit':
        Timer.run(() => unawaited(requestQuit()));
        break;
    }
  }

  Future<void> showMainWindow() async {
    if (!isDesktop) return;
    try {
      if (await windowManager.isMinimized()) {
        await windowManager.restore();
      }
      await windowManager.show();
      await windowManager.focus();
    } catch (_) {}
  }

  Future<void> forceDestroyWindow() async {
    if (!isDesktop) return;
    try {
      windowManager.removeListener(this);
    } catch (_) {}
    try {
      trayManager.removeListener(this);
      if (destroyTrayOverride != null) {
        await destroyTrayOverride!();
      } else {
        await trayManager.destroy();
      }
    } catch (_) {}
    try {
      if (destroyWindowOverride != null) {
        await destroyWindowOverride!();
      } else {
        await windowManager.setPreventClose(false);
        await windowManager.destroy();
      }
    } catch (_) {}
    // 兜底退出：macOS 关闭主窗口默认不退出进程，或窗口处于隐藏态时确保进程彻底退出
    Timer(const Duration(milliseconds: 250), () => _exitProcess(0));
  }

  /// 查询操作系统中 GUI 客户端的真实开机自启动状态（实时读取注册表 / LaunchAgent / XDG 文件）。
  Future<AutostartStatus> queryAutostartStatus() async {
    if (queryAutostartOverride != null) {
      return queryAutostartOverride!();
    }
    if (!isDesktop) {
      return const AutostartStatus(enabled: false, backend: 'unsupported', targetPath: '');
    }
    if (Platform.isWindows) {
      return _queryWindowsAutostart();
    }
    if (Platform.isMacOS) {
      return _queryMacOSAutostart();
    }
    if (Platform.isLinux) {
      return _queryLinuxAutostart();
    }
    return const AutostartStatus(enabled: false, backend: 'unsupported', targetPath: '');
  }

  /// 开启或关闭桌面端开机自启动，并在写入后回读操作系统真实状态。
  Future<AutostartStatus> setAutostartEnabled(bool enabled) async {
    if (setAutostartOverride != null) {
      return setAutostartOverride!(enabled);
    }
    if (!isDesktop) {
      return const AutostartStatus(enabled: false, backend: 'unsupported', targetPath: '');
    }
    if (Platform.isWindows) {
      await _setWindowsAutostart(enabled);
      return _queryWindowsAutostart();
    }
    if (Platform.isMacOS) {
      await _setMacOSAutostart(enabled);
      return _queryMacOSAutostart();
    }
    if (Platform.isLinux) {
      await _setLinuxAutostart(enabled);
      return _queryLinuxAutostart();
    }
    return const AutostartStatus(enabled: false, backend: 'unsupported', targetPath: '');
  }

  Future<AutostartStatus> _queryWindowsAutostart() async {
    const targetPath = '$_winRunKey\\$_winRunValueName';
    try {
      final res = await Process.run(
        'reg',
        ['query', _winRunKey, '/v', _winRunValueName],
        stdoutEncoding: systemEncoding,
        stderrEncoding: systemEncoding,
      );
      if (res.exitCode != 0) {
        return const AutostartStatus(
          enabled: false,
          backend: 'windows-registry',
          targetPath: targetPath,
        );
      }
      final cmd = parseWindowsRegSz(res.stdout?.toString() ?? '');
      if (cmd == null || cmd.isEmpty) {
        return const AutostartStatus(
          enabled: false,
          backend: 'windows-registry',
          targetPath: targetPath,
        );
      }

      // 检查 Windows 任务管理器 / 启动应用中的 StartupApproved 禁用覆盖状态
      final approvedRes = await Process.run(
        'reg',
        ['query', _winStartupApprovedKey, '/v', _winRunValueName],
        stdoutEncoding: systemEncoding,
        stderrEncoding: systemEncoding,
      );
      if (approvedRes.exitCode == 0 &&
          isWindowsStartupApprovedDisabledOutput(approvedRes.stdout?.toString() ?? '')) {
        return const AutostartStatus(
          enabled: false,
          backend: 'windows-registry',
          targetPath: targetPath,
          detail: '已在 Windows 任务管理器/启动应用中禁用，重新开启将恢复生效',
        );
      }
      return const AutostartStatus(
        enabled: true,
        backend: 'windows-registry',
        targetPath: targetPath,
      );
    } catch (_) {
      return const AutostartStatus(
        enabled: false,
        backend: 'windows-registry',
        targetPath: targetPath,
        detail: '无法读取 Windows 注册表启动项状态',
      );
    }
  }

  Future<void> _setWindowsAutostart(bool enabled) async {
    if (enabled) {
      final exe = Platform.resolvedExecutable;
      final r = await Process.run(
        'reg',
        ['add', _winRunKey, '/v', _winRunValueName, '/t', 'REG_SZ', '/d', '"$exe"', '/f'],
        stdoutEncoding: systemEncoding,
        stderrEncoding: systemEncoding,
      );
      if (r.exitCode != 0) {
        throw StateError('写入 Windows 启动项失败：${r.stderr}');
      }
      // 清除可能残留的任务管理器禁用覆盖记录
      await Process.run(
        'reg',
        ['delete', _winStartupApprovedKey, '/v', _winRunValueName, '/f'],
        stdoutEncoding: systemEncoding,
        stderrEncoding: systemEncoding,
      );
      return;
    }

    await Process.run(
      'reg',
      ['delete', _winRunKey, '/v', _winRunValueName, '/f'],
      stdoutEncoding: systemEncoding,
      stderrEncoding: systemEncoding,
    );
    await Process.run(
      'reg',
      ['delete', _winStartupApprovedKey, '/v', _winRunValueName, '/f'],
      stdoutEncoding: systemEncoding,
      stderrEncoding: systemEncoding,
    );
  }

  String _macOSLaunchAgentPath() {
    final home = Platform.environment['HOME'] ?? '';
    return '$home/Library/LaunchAgents/$_macLaunchAgentLabel.plist';
  }

  Future<AutostartStatus> _queryMacOSAutostart() async {
    final path = _macOSLaunchAgentPath();
    final f = File(path);
    if (!await f.exists()) {
      return AutostartStatus(
        enabled: false,
        backend: 'macos-launchagent',
        targetPath: path,
      );
    }
    try {
      final content = await f.readAsString();
      final enabled = parseMacOSLaunchAgentEnabled(content);
      return AutostartStatus(
        enabled: enabled,
        backend: 'macos-launchagent',
        targetPath: path,
        detail: enabled ? '' : 'LaunchAgent plist 存在但未开启 RunAtLoad 或已被禁用',
      );
    } catch (_) {
      return AutostartStatus(
        enabled: false,
        backend: 'macos-launchagent',
        targetPath: path,
      );
    }
  }

  Future<void> _setMacOSAutostart(bool enabled) async {
    final path = _macOSLaunchAgentPath();
    final f = File(path);
    if (!enabled) {
      if (await f.exists()) {
        await f.delete();
      }
      return;
    }
    await f.parent.create(recursive: true);
    final exe = _escapeXml(Platform.resolvedExecutable);
    final plist = '<?xml version="1.0" encoding="UTF-8"?>\n'
        '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n'
        '<plist version="1.0">\n'
        '<dict>\n'
        '\t<key>Label</key>\n'
        '\t<string>$_macLaunchAgentLabel</string>\n'
        '\t<key>ProgramArguments</key>\n'
        '\t<array>\n'
        '\t\t<string>$exe</string>\n'
        '\t</array>\n'
        '\t<key>RunAtLoad</key>\n'
        '\t<true/>\n'
        '\t<key>ProcessType</key>\n'
        '\t<string>Interactive</string>\n'
        '</dict>\n'
        '</plist>\n';
    await f.writeAsString(plist);
  }

  String _linuxXdgAutostartPath() {
    final xdg = Platform.environment['XDG_CONFIG_HOME'];
    final cfgBase = (xdg != null && xdg.isNotEmpty)
        ? xdg
        : '${Platform.environment['HOME'] ?? ''}/.config';
    return '$cfgBase/autostart/multi-share.desktop';
  }

  Future<AutostartStatus> _queryLinuxAutostart() async {
    final path = _linuxXdgAutostartPath();
    final f = File(path);
    if (!await f.exists()) {
      return AutostartStatus(
        enabled: false,
        backend: 'linux-xdg-autostart',
        targetPath: path,
      );
    }
    try {
      final content = await f.readAsString();
      final enabled = parseLinuxXdgAutostartEnabled(content);
      return AutostartStatus(
        enabled: enabled,
        backend: 'linux-xdg-autostart',
        targetPath: path,
        detail: enabled ? '' : '桌面自启动条目已标记为禁用（Hidden=true 或 X-GNOME-Autostart-enabled=false）',
      );
    } catch (_) {
      return AutostartStatus(
        enabled: false,
        backend: 'linux-xdg-autostart',
        targetPath: path,
      );
    }
  }

  Future<void> _setLinuxAutostart(bool enabled) async {
    final path = _linuxXdgAutostartPath();
    final f = File(path);
    if (!enabled) {
      if (await f.exists()) {
        await f.delete();
      }
      return;
    }
    await f.parent.create(recursive: true);
    final exe = Platform.resolvedExecutable;
    final exeDir = File(exe).parent.path;
    final iconCandidates = [
      '$exeDir/multi-share.png',
      '$exeDir/data/flutter_assets/assets/app_icon.png',
    ];
    var iconLine = 'Icon=multi-share\n';
    for (final candidate in iconCandidates) {
      if (await File(candidate).exists()) {
        iconLine = 'Icon=$candidate\n';
        break;
      }
    }
    await f.writeAsString(
      '[Desktop Entry]\n'
      'Type=Application\n'
      'Version=1.0\n'
      'Name=multi-share\n'
      'Comment=跨平台文件与文本分享客户端\n'
      'Exec="$exe"\n'
      '$iconLine'
      'Terminal=false\n'
      'Hidden=false\n'
      'X-GNOME-Autostart-enabled=true\n',
    );
  }

  static String _escapeXml(String s) {
    return s
        .replaceAll('&', '&amp;')
        .replaceAll('<', '&lt;')
        .replaceAll('>', '&gt;')
        .replaceAll('"', '&quot;')
        .replaceAll("'", '&apos;');
  }

  /// 解析 `reg query` 返回的 REG_SZ / REG_EXPAND_SZ 值。
  @visibleForTesting
  static String? parseWindowsRegSz(String stdout) {
    final match = RegExp(r'REG_(?:EXPAND_)?SZ\s+(.+)$', multiLine: true).firstMatch(stdout);
    final val = match?.group(1)?.trim();
    if (val == null || val.isEmpty) return null;
    return val;
  }

  /// 判断 `reg query` 返回的 StartupApproved REG_BINARY 首字节是否处于禁用状态（奇数表示禁用）。
  @visibleForTesting
  static bool isWindowsStartupApprovedDisabledOutput(String stdout) {
    final match = RegExp(r'REG_BINARY\s+([0-9A-Fa-f]{2,})', multiLine: true).firstMatch(stdout);
    final hex = match?.group(1);
    if (hex == null || hex.length < 2) return false;
    final firstByte = int.tryParse(hex.substring(0, 2), radix: 16);
    if (firstByte == null) return false;
    return (firstByte & 0x01) == 1;
  }

  /// 解析 macOS LaunchAgent plist 是否处于真实启用状态。
  @visibleForTesting
  static bool parseMacOSLaunchAgentEnabled(String content) {
    final hasRunAtLoad = RegExp(r'<key>\s*RunAtLoad\s*</key>\s*<true\s*/>').hasMatch(content);
    final isDisabled = RegExp(r'<key>\s*Disabled\s*</key>\s*<true\s*/>').hasMatch(content);
    final hasProgram = RegExp(r'<key>\s*(?:ProgramArguments|Program)\s*</key>').hasMatch(content);
    return hasRunAtLoad && !isDisabled && hasProgram;
  }

  /// 解析 Linux XDG autostart `.desktop` 文件是否处于真实启用状态。
  @visibleForTesting
  static bool parseLinuxXdgAutostartEnabled(String content) {
    var hasExec = false;
    var disabled = false;
    for (final rawLine in content.split('\n')) {
      final line = rawLine.trim();
      if (line.isEmpty || line.startsWith('#')) continue;
      final idx = line.indexOf('=');
      if (idx <= 0) continue;
      final key = line.substring(0, idx).trim();
      final val = line.substring(idx + 1).trim();
      if (key == 'Exec' && val.isNotEmpty) {
        hasExec = true;
      } else if (key == 'Hidden' && val.toLowerCase() == 'true') {
        disabled = true;
      } else if (key == 'X-GNOME-Autostart-enabled' && val.toLowerCase() == 'false') {
        disabled = true;
      }
    }
    return hasExec && !disabled;
  }

  /// Windows 运行时一键写入 HKCU\Software\Classes\multishare 深链协议。
  Future<bool> registerWindowsProtocol() async {
    if (!Platform.isWindows) return false;
    final exe = Platform.resolvedExecutable;
    final r1 = await Process.run('reg', [
      'add',
      r'HKCU\Software\Classes\multishare',
      '/ve',
      '/d',
      'URL:multi-share Protocol',
      '/f',
    ]);
    final r2 = await Process.run('reg', [
      'add',
      r'HKCU\Software\Classes\multishare',
      '/v',
      'URL Protocol',
      '/d',
      '',
      '/f',
    ]);
    final r3 = await Process.run('reg', [
      'add',
      r'HKCU\Software\Classes\multishare\shell\open\command',
      '/ve',
      '/d',
      '"$exe" "%1"',
      '/f',
    ]);
    return r1.exitCode == 0 && r2.exitCode == 0 && r3.exitCode == 0;
  }

  /// Linux 运行时写入 .desktop 并调用 xdg-mime 注册 multishare:// 深链协议。
  Future<bool> registerLinuxProtocol() async {
    if (!Platform.isLinux) return false;
    final home = Platform.environment['HOME'];
    if (home == null || home.isEmpty) return false;
    try {
      final appsDir = Directory('$home/.local/share/applications');
      if (!await appsDir.exists()) {
        await appsDir.create(recursive: true);
      }
      final desktopFile = File('${appsDir.path}/multi-share.desktop');
      final exe = Platform.resolvedExecutable;
      final exeDir = File(exe).parent.path;
      final iconCandidates = [
        '$exeDir/multi-share.png',
        '$exeDir/data/flutter_assets/assets/app_icon.png',
      ];
      var iconLine = 'Icon=multi-share\n';
      for (final candidate in iconCandidates) {
        if (await File(candidate).exists()) {
          iconLine = 'Icon=$candidate\n';
          break;
        }
      }
      await desktopFile.writeAsString(
        '[Desktop Entry]\n'
        'Name=multi-share\n'
        'Comment=跨平台文件与文本分享客户端\n'
        'Exec="$exe" %u\n'
        '$iconLine'
        'Terminal=false\n'
        'Type=Application\n'
        'Categories=Network;FileTransfer;Utility;\n'
        'MimeType=x-scheme-handler/multishare;\n',
      );
      final r = await Process.run(
        'xdg-mime',
        ['default', 'multi-share.desktop', 'x-scheme-handler/multishare'],
      );
      return r.exitCode == 0;
    } catch (_) {
      return false;
    }
  }

  /// iOS 保存安全作用域文件书签（Security-Scoped Bookmark）。
  Future<String?> saveIOSSecurityBookmark(String path) async {
    if (!isIOS) return null;
    try {
      return await _nativeChannel.invokeMethod<String>('saveSecurityBookmark', {'path': path});
    } catch (_) {
      return null;
    }
  }

  /// iOS 解析并激活安全作用域文件书签，返回 resolved path 与是否失效。
  Future<({String path, bool stale})?> resolveIOSSecurityBookmark(String bookmark) async {
    if (!isIOS) return null;
    try {
      final raw = await _nativeChannel.invokeMapMethod<String, dynamic>(
        'resolveSecurityBookmark',
        {'bookmark': bookmark},
      );
      if (raw == null) return null;
      return (
        path: (raw['path'] ?? '') as String,
        stale: (raw['stale'] ?? true) as bool,
      );
    } catch (_) {
      return (path: '', stale: true);
    }
  }

  /// Android 前台保活通知服务开关。
  Future<void> setAndroidForegroundService({
    required bool enabled,
    String title = 'multi-share 正在后台做种',
    String text = '保持活跃文件分享与传输不中断',
  }) async {
    if (!isAndroid) return;
    try {
      await _nativeChannel.invokeMethod(
        enabled ? 'startForegroundService' : 'stopForegroundService',
        enabled ? {'title': title, 'text': text} : null,
      );
    } catch (_) {}
  }

  /// 接收 Android 系统 Share Sheet 传入的初始分享数据。
  Future<Map<String, dynamic>?> getInitialSharedIntent() async {
    if (!isAndroid) return null;
    try {
      final raw = await _nativeChannel.invokeMapMethod<String, dynamic>('getInitialSharedIntent');
      return raw;
    } catch (_) {
      return null;
    }
  }

  /// 移动端保持屏幕常亮开关（主要供 iOS 文件分享期间使用）。
  Future<void> setWakelock(bool enable) async {
    try {
      if (enable) {
        await WakelockPlus.enable();
      } else {
        await WakelockPlus.disable();
      }
    } catch (_) {}
  }

  void dispose() {
    _linkSub?.cancel();
    if (isDesktop) {
      try {
        windowManager.removeListener(this);
        trayManager.removeListener(this);
      } catch (_) {}
    }
  }
}
