// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:io';

import 'package:app_links/app_links.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:tray_manager/legacy.dart';
import 'package:wakelock_plus/wakelock_plus.dart';
import 'package:window_manager/legacy.dart';

/// 封装桌面与移动 5 端的原生系统集成（托盘保活、深链、前台服务、常亮锁与 Share Sheet）。
class PlatformService with WindowListener, TrayListener {
  static const MethodChannel _nativeChannel = MethodChannel('com.multishare/native');

  final AppLinks _appLinks = AppLinks();
  StreamSubscription<Uri>? _linkSub;

  VoidCallback? onShowWindow;
  VoidCallback? onQuickShareClipboard;
  VoidCallback? onOpenLinkDialog;
  Future<void> Function()? onQuitApp;
  void Function(Uri uri)? onDeepLink;

  bool get isDesktop =>
      !kIsWeb && (Platform.isWindows || Platform.isMacOS || Platform.isLinux);
  bool get isAndroid => !kIsWeb && Platform.isAndroid;
  bool get isIOS => !kIsWeb && Platform.isIOS;

  Future<void> init() async {
    if (isDesktop) {
      try {
        await windowManager.ensureInitialized();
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

  @override
  void onWindowClose() async {
    // 桌面端点击关闭默认隐藏至系统托盘保活做种
    try {
      await windowManager.hide();
    } catch (_) {}
  }

  @override
  void onTrayIconMouseDown() {
    onShowWindow?.call();
  }

  @override
  void onTrayMenuItemClick(MenuItem menuItem) {
    switch (menuItem.key) {
      case 'show':
        onShowWindow?.call();
        break;
      case 'clipboard':
        onShowWindow?.call();
        onQuickShareClipboard?.call();
        break;
      case 'open_link':
        onShowWindow?.call();
        onOpenLinkDialog?.call();
        break;
      case 'quit':
        onQuitApp?.call();
        break;
    }
  }

  Future<void> showMainWindow() async {
    if (!isDesktop) return;
    try {
      await windowManager.show();
      await windowManager.focus();
    } catch (_) {}
  }

  Future<void> forceDestroyWindow() async {
    if (!isDesktop) return;
    try {
      await windowManager.setPreventClose(false);
      await windowManager.destroy();
    } catch (_) {}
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
