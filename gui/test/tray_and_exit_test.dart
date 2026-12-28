// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:multi_share_gui/screens/settings_screen.dart';
import 'package:multi_share_gui/services/core_bridge.dart';
import 'package:multi_share_gui/services/local_api_client.dart';
import 'package:multi_share_gui/services/platform_service.dart';
import 'package:multi_share_gui/state/app_state.dart';
import 'package:multi_share_gui/theme/app_theme.dart';
import 'package:tray_manager/legacy.dart';

class _PassThroughHttpOverrides extends HttpOverrides {}

void main() {
  test('右键系统托盘图标在 Windows/macOS 主动弹出菜单，Linux 交由面板托管', () async {
    var popUpCount = 0;
    final winPlatform = PlatformService(
      isDesktopOverride: true,
      isLinuxOverride: false,
      popUpTrayMenuOverride: () async {
        popUpCount++;
      },
    );

    winPlatform.onTrayIconRightMouseDown();
    await Future<void>.delayed(Duration.zero);
    expect(popUpCount, 1);

    final linuxPlatform = PlatformService(
      isDesktopOverride: true,
      isLinuxOverride: true,
      popUpTrayMenuOverride: () async {
        popUpCount++;
      },
    );
    linuxPlatform.onTrayIconRightMouseDown();
    await Future<void>.delayed(Duration.zero);
    expect(popUpCount, 1);
  });

  test('托盘菜单点击各项通过异步调度触发对应回调且支持退出', () async {
    final events = <String>[];
    final platform = PlatformService(isDesktopOverride: true, isLinuxOverride: false);
    platform.onShowWindow = () => events.add('show');
    platform.onQuickShareClipboard = () => events.add('clipboard');
    platform.onOpenLinkDialog = () => events.add('open_link');
    platform.onQuitApp = () async => events.add('quit');

    platform.onTrayMenuItemClick(MenuItem(key: 'show', label: '显示主窗口'));
    platform.onTrayMenuItemClick(MenuItem(key: 'clipboard', label: '快速分享剪贴板'));
    platform.onTrayMenuItemClick(MenuItem(key: 'open_link', label: '打开分享链接'));
    platform.onTrayMenuItemClick(MenuItem(key: 'quit', label: '退出 multi-share'));

    // 确认在原生回调栈内不直接同步执行，而在下一轮事件循环触发
    expect(events, isEmpty);
    await Future<void>.delayed(Duration.zero);
    expect(events, ['show', 'show', 'clipboard', 'show', 'open_link', 'quit']);
  });

  test('关闭窗口行为按 minimizeToTrayOnClose 切换隐藏托盘或直接退出', () async {
    var hidden = 0;
    var quit = 0;
    final platform = PlatformService(
      isDesktopOverride: true,
      isLinuxOverride: false,
      hideWindowOverride: () async => hidden++,
    );
    platform.onQuitApp = () async => quit++;

    platform.minimizeToTrayOnClose = true;
    platform.onWindowClose();
    await Future<void>.delayed(Duration.zero);
    expect(hidden, 1);
    expect(quit, 0);

    platform.minimizeToTrayOnClose = false;
    platform.onWindowClose();
    await Future<void>.delayed(Duration.zero);
    expect(hidden, 1);
    expect(quit, 1);
  });

  test('forceDestroyWindow 清理托盘图标、销毁窗口并触发退出兜底', () async {
    final order = <String>[];
    final platform = PlatformService(
      isDesktopOverride: true,
      isLinuxOverride: false,
      destroyTrayOverride: () async => order.add('tray_destroy'),
      destroyWindowOverride: () async => order.add('window_destroy'),
      exitProcess: (code) => order.add('exit:$code'),
    );

    await platform.forceDestroyWindow();
    expect(order, ['tray_destroy', 'window_destroy']);

    await Future<void>.delayed(const Duration(milliseconds: 300));
    expect(order, ['tray_destroy', 'window_destroy', 'exit:0']);
  });

  testWidgets('设置页展示系统托盘保活开关与退出应用按钮并联动状态', (tester) async {
    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    var quitTapped = 0;
    final platform = PlatformService(isDesktopOverride: true, isLinuxOverride: false);
    final state = AppState(bridge: CoreBridge(), platform: platform);

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(
          body: AnimatedBuilder(
            animation: state,
            builder: (_, _) => SettingsScreen(
              state: state,
              onQuitApp: () => quitTapped++,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    final switchFinder = find.byKey(const Key('switch_minimize_to_tray'));
    final quitBtnFinder = find.byKey(const Key('btn_settings_quit'));

    await tester.ensureVisible(quitBtnFinder);
    await tester.pumpAndSettle();
    expect(switchFinder, findsOneWidget);
    expect(quitBtnFinder, findsOneWidget);
    expect(state.minimizeToTrayOnClose, isTrue);
    expect(platform.minimizeToTrayOnClose, isTrue);

    await tester.ensureVisible(switchFinder);
    await tester.pumpAndSettle();
    await tester.tap(switchFinder);
    await tester.pumpAndSettle();
    expect(state.minimizeToTrayOnClose, isFalse);
    expect(platform.minimizeToTrayOnClose, isFalse);

    await tester.ensureVisible(quitBtnFinder);
    await tester.pumpAndSettle();
    await tester.tap(quitBtnFinder);
    await tester.pumpAndSettle();
    expect(quitTapped, 1);
  });

  test('各桌面平台真实开机自启动状态解析（Windows 注册表与 StartupApproved / macOS plist / Linux XDG）', () {
    // Windows REG_SZ
    const regOut = '''
HKEY_CURRENT_USER\\Software\\Microsoft\\Windows\\CurrentVersion\\Run
    multi-share    REG_SZ    "C:\\Program Files\\multi-share\\multi_share_gui.exe"
''';
    expect(
      PlatformService.parseWindowsRegSz(regOut),
      '"C:\\Program Files\\multi-share\\multi_share_gui.exe"',
    );
    expect(PlatformService.parseWindowsRegSz('ERROR: The system was unable to find'), isNull);

    // Windows StartupApproved 二进制首字节：偶数启用，奇数禁用
    expect(
      PlatformService.isWindowsStartupApprovedDisabledOutput(
        '    multi-share    REG_BINARY    020000000000000000000000',
      ),
      isFalse,
    );
    expect(
      PlatformService.isWindowsStartupApprovedDisabledOutput(
        '    multi-share    REG_BINARY    0300000039BCD62EBC94DB01',
      ),
      isTrue,
    );

    // macOS LaunchAgent plist
    const plistEnabled = '''
<plist version="1.0"><dict>
  <key>Label</key><string>com.multishare.gui</string>
  <key>ProgramArguments</key><array><string>/Applications/multi-share.app/Contents/MacOS/multi_share_gui</string></array>
  <key>RunAtLoad</key><true/>
</dict></plist>
''';
    expect(PlatformService.parseMacOSLaunchAgentEnabled(plistEnabled), isTrue);
    expect(
      PlatformService.parseMacOSLaunchAgentEnabled(
        plistEnabled.replaceFirst('</dict>', '<key>Disabled</key><true/></dict>'),
      ),
      isFalse,
    );

    // Linux XDG .desktop
    const desktopEnabled = '''
[Desktop Entry]
Type=Application
Name=multi-share
Exec="/usr/bin/multi_share_gui"
X-GNOME-Autostart-enabled=true
''';
    expect(PlatformService.parseLinuxXdgAutostartEnabled(desktopEnabled), isTrue);
    expect(PlatformService.parseLinuxXdgAutostartEnabled('${desktopEnabled}Hidden=true\n'), isFalse);
    expect(
      PlatformService.parseLinuxXdgAutostartEnabled(
        desktopEnabled.replaceFirst('X-GNOME-Autostart-enabled=true', 'X-GNOME-Autostart-enabled=false'),
      ),
      isFalse,
    );
  });

  testWidgets('设置页开机自启动开关按系统真实状态初始化、切换并回读，写入失败时不虚报状态', (tester) async {
    tester.view.physicalSize = const Size(1280, 960);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    var realOsEnabled = true;
    var blockEnable = false;

    final platform = PlatformService(
      isDesktopOverride: true,
      isLinuxOverride: false,
      queryAutostartOverride: () async => AutostartStatus(
        enabled: realOsEnabled,
        backend: 'windows-registry',
        targetPath: r'HKCU\Software\Microsoft\Windows\CurrentVersion\Run\multi-share',
        detail: blockEnable ? '已在 Windows 任务管理器/启动应用中禁用' : '',
      ),
      setAutostartOverride: (target) async {
        if (target && blockEnable) {
          realOsEnabled = false;
        } else {
          realOsEnabled = target;
        }
        return AutostartStatus(
          enabled: realOsEnabled,
          backend: 'windows-registry',
          targetPath: r'HKCU\Software\Microsoft\Windows\CurrentVersion\Run\multi-share',
          detail: blockEnable ? '已在 Windows 任务管理器/启动应用中禁用' : '',
        );
      },
    );
    final state = AppState(bridge: CoreBridge(), platform: platform);

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(
          body: AnimatedBuilder(
            animation: state,
            builder: (_, _) => SettingsScreen(state: state),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    final autoSwitch = find.byKey(const Key('switch_autostart'));
    await tester.ensureVisible(autoSwitch);
    await tester.pumpAndSettle();

    // 初始按系统真实状态（true）展示
    expect(tester.widget<SwitchListTile>(autoSwitch).value, isTrue);
    expect(find.text('自启动已开启'), findsOneWidget);

    // 点击关闭 -> 真实状态变为 false
    await tester.tap(autoSwitch);
    await tester.pumpAndSettle();
    expect(realOsEnabled, isFalse);
    expect(tester.widget<SwitchListTile>(autoSwitch).value, isFalse);
    expect(find.text('自启动未开启'), findsOneWidget);

    // 模拟系统阻止开启 -> 回读真实状态保持 false，按钮不虚报开启
    blockEnable = true;
    await tester.tap(autoSwitch);
    await tester.pumpAndSettle();
    expect(tester.widget<SwitchListTile>(autoSwitch).value, isFalse);
    expect(find.text('已在 Windows 任务管理器/启动应用中禁用'), findsWidgets);

    // 模拟外部在系统设置中改为开启，窗口重新获得焦点后自动同步真实状态
    blockEnable = false;
    realOsEnabled = true;
    await state.refreshAutostartStatus();
    await tester.pumpAndSettle();
    expect(tester.widget<SwitchListTile>(autoSwitch).value, isTrue);
    expect(find.text('自启动已开启'), findsOneWidget);
  });

  test('SSE 长连接静默期间 cancel 与 AppState.shutdown 不再挂死退出流程', () async {
    await HttpOverrides.runZoned(() async {
      var shutdownRequested = false;
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(() => server.close(force: true));

      server.listen((req) async {
        if (req.uri.path == '/local/v1/events') {
          req.response.headers.contentType = ContentType('text', 'event-stream');
          req.response.bufferOutput = false;
          req.response.write('event: ready\ndata: {"node_id":"test"}\n\n');
          await req.response.flush();
          // 模拟静默 SSE 长连接，不主动关闭响应
          return;
        }
        if (req.uri.path == '/local/v1/shutdown') {
          shutdownRequested = true;
          req.response.headers.contentType = ContentType.json;
          req.response.write('{"ok":true}');
          await req.response.close();
          return;
        }
        req.response.statusCode = HttpStatus.notFound;
        await req.response.close();
      });

      final client = LocalApiClient(port: server.port, token: 'test-token');
      addTearDown(client.dispose);
      final ready = Completer<String>();
      final sub = client.subscribeEvents().listen((evt) {
        if (!ready.isCompleted) ready.complete(evt);
      });
      expect(await ready.future.timeout(const Duration(seconds: 2)), 'ready');

      final sw = Stopwatch()..start();
      await sub.cancel().timeout(const Duration(seconds: 1));
      expect(sw.elapsedMilliseconds, lessThan(1000));

      // 验证 AppState.shutdown() 会触发 /local/v1/shutdown 并快速返回
      final platform = PlatformService(isDesktopOverride: true, isLinuxOverride: false);
      final client2 = LocalApiClient(port: server.port, token: 'test-token');
      final state2 = AppState(bridge: CoreBridge(), platform: platform);
      state2.api = client2;
      await state2.shutdown().timeout(const Duration(seconds: 2));
      expect(shutdownRequested, isTrue);
    }, createHttpClient: (ctx) => _PassThroughHttpOverrides().createHttpClient(ctx));
  });
}
