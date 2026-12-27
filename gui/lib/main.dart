import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'models/models.dart';
import 'screens/domains_screen.dart';
import 'screens/lan_screen.dart';
import 'screens/my_shares_screen.dart';
import 'screens/settings_screen.dart';
import 'screens/transfers_screen.dart';
import 'services/core_bridge.dart';
import 'services/platform_service.dart';
import 'state/app_state.dart';
import 'widgets/link_preview_dialog.dart';
import 'widgets/publish_dialog.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(const MultiShareApp());
}

class MultiShareApp extends StatefulWidget {
  const MultiShareApp({super.key});

  @override
  State<MultiShareApp> createState() => _MultiShareAppState();
}

class _MultiShareAppState extends State<MultiShareApp> {
  final PlatformService _platform = PlatformService();
  late final AppState _state = AppState(
    bridge: CoreBridge(),
    platform: _platform,
  );
  final GlobalKey<NavigatorState> _navKey = GlobalKey<NavigatorState>();
  int _selectedIndex = 0;

  @override
  void initState() {
    super.initState();
    _platform.onShowWindow = () => _platform.showMainWindow();
    _platform.onQuickShareClipboard = () async {
      final data = await Clipboard.getData(Clipboard.kTextPlain);
      if (data?.text != null && data!.text!.isNotEmpty) {
        _openPublishDialog(initialText: data.text!);
      } else {
        _openPublishDialog();
      }
    };
    _platform.onOpenLinkDialog = () => _openLinkPreviewDialog();
    _platform.onQuitApp = () async {
      await _state.shutdown();
      await _platform.forceDestroyWindow();
    };
    _platform.onDeepLink = (uri) {
      _state.queueDeepLink(uri);
      _handlePendingDeepLink();
    };
    _platform.onSharedIntent = _handleSharedIntent;
    _platform.init();
    _state.bootstrap().then((_) async {
      _handlePendingDeepLink();
      if (_platform.isAndroid) {
        final shared = await _platform.getInitialSharedIntent();
        if (shared != null) {
          _handleSharedIntent(shared);
        }
      }
    });
  }

  void _handleSharedIntent(Map<String, dynamic> shared) {
    if (shared['kind'] == 'text') {
      _openPublishDialog(initialText: shared['text'] as String?);
    } else if (shared['kind'] == 'files') {
      final uris = (shared['uris'] as List?)?.cast<String>();
      if (uris != null && uris.isNotEmpty) {
        _openPublishDialog(initialPaths: uris);
      }
    }
  }

  @override
  void dispose() {
    _platform.dispose();
    _state.dispose();
    super.dispose();
  }

  void _handlePendingDeepLink() {
    final uri = _state.consumeDeepLink();
    if (uri == null || uri.scheme != 'multishare') return;
    if (uri.host == 'open') {
      _openLinkPreviewDialog(initialUrl: uri.toString());
    } else if (uri.host == 'join') {
      setState(() => _selectedIndex = 0);
      _openJoinDeepLinkDialog(
        serverUrl: uri.queryParameters['server'] ?? '',
        domainName: uri.queryParameters['domain'] ?? '',
      );
    }
  }

  Future<void> _openJoinDeepLinkDialog({
    required String serverUrl,
    required String domainName,
  }) async {
    final ctx = _navKey.currentContext;
    if (ctx == null || _state.api == null) return;
    final srvCtrl = TextEditingController(text: serverUrl);
    final domCtrl = TextEditingController(text: domainName);
    final pwdCtrl = TextEditingController();
    final ok = await showDialog<bool>(
      context: ctx,
      builder: (dctx) => AlertDialog(
        title: const Text('通过深链加入域'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: srvCtrl,
              decoration: const InputDecoration(
                labelText: '服务端地址（留空使用已添加的首个服务端）',
                border: OutlineInputBorder(),
                isDense: true,
              ),
            ),
            const SizedBox(height: 10),
            TextField(
              controller: domCtrl,
              decoration: const InputDecoration(
                labelText: '域名称',
                border: OutlineInputBorder(),
                isDense: true,
              ),
            ),
            const SizedBox(height: 10),
            TextField(
              controller: pwdCtrl,
              obscureText: true,
              decoration: const InputDecoration(
                labelText: '域密码（留空表示无密码域）',
                border: OutlineInputBorder(),
                isDense: true,
              ),
            ),
          ],
        ),
        actions: [
          TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
          FilledButton(onPressed: () => Navigator.of(dctx).pop(true), child: const Text('确认加入')),
        ],
      ),
    );
    if (ok == true && domCtrl.text.trim().isNotEmpty) {
      try {
        var targetServer = srvCtrl.text.trim();
        if (targetServer.isNotEmpty) {
          final exists = (_state.status?.servers ?? const <ServerStatus>[])
              .any((s) => s.baseUrl == targetServer || s.name == targetServer || s.serverId == targetServer);
          if (!exists) {
            await _state.api!.addServer(url: targetServer);
            await Future<void>.delayed(const Duration(milliseconds: 800));
            await _state.refreshAll();
          }
        }
        await _state.api!.joinDomain(
          server: targetServer,
          domain: domCtrl.text.trim(),
          password: pwdCtrl.text,
        );
        await _state.refreshAll();
      } catch (e) {
        if (ctx.mounted) {
          ScaffoldMessenger.of(ctx).showSnackBar(SnackBar(content: Text('加入域失败：$e')));
        }
      }
    }
    srvCtrl.dispose();
    domCtrl.dispose();
    pwdCtrl.dispose();
  }

  Future<void> _openPublishDialog({String? initialText, List<String>? initialPaths}) async {
    final ctx = _navKey.currentContext;
    if (ctx == null || _state.api == null) return;
    List<String> publishedPaths = const [];
    final res = await showDialog<PublishResult>(
      context: ctx,
      builder: (_) => PublishDialog(
        servers: _state.status?.servers ?? const [],
        domains: _state.domains,
        initialText: initialText,
        initialPaths: initialPaths,
        onPublish: (opts) {
          publishedPaths = opts.paths;
          return _state.api!.publishShare(opts);
        },
      ),
    );
    if (res != null && ctx.mounted) {
      if (_platform.isIOS && res.kind != 'text' && publishedPaths.isNotEmpty) {
        await _state.persistIOSBookmarksForShare(res.shareId, publishedPaths);
      }
      await _state.refreshAll();
      if (!ctx.mounted) return;
      await showDialog<void>(
        context: ctx,
        builder: (_) => UrlSummaryDialog(
          title: res.title,
          urls: res.urls,
          warnings: res.warnings,
        ),
      );
    }
  }

  Future<void> _openLinkPreviewDialog({String? initialUrl}) async {
    final ctx = _navKey.currentContext;
    if (ctx == null || _state.api == null) return;
    await showDialog<void>(
      context: ctx,
      builder: (_) => LinkPreviewDialog(
        initialUrl: initialUrl,
        defaultOutputDir: _state.defaultDownloadDir,
        onInspect: ({
          required String url,
          String passcode = '',
          String domainName = '',
          String domainPassword = '',
        }) =>
            _state.api!.inspectLink(
          url: url,
          passcode: passcode,
          domainName: domainName,
          domainPassword: domainPassword,
        ),
        onDownload: ({
          required String rawUrl,
          required String outputDir,
          String passcode = '',
          String domainName = '',
          String domainPassword = '',
          int fileIndex = 0,
          bool zipMode = false,
        }) async {
          final r = await _state.api!.downloadLink(
            rawUrl: rawUrl,
            outputDir: outputDir,
            passcode: passcode,
            domainName: domainName,
            domainPassword: domainPassword,
            fileIndex: fileIndex,
            zipMode: zipMode,
          );
          await _state.refreshAll();
          return r;
        },
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      navigatorKey: _navKey,
      title: 'multi-share',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: const Color(0xFF3B82F6), brightness: Brightness.dark),
        useMaterial3: true,
      ),
      home: AnimatedBuilder(
        animation: _state,
        builder: (context, _) {
          if (_state.initializing) {
            return const Scaffold(
              body: Center(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    CircularProgressIndicator(),
                    SizedBox(height: 12),
                    Text('正在启动 multi-share 本地核心…'),
                  ],
                ),
              ),
            );
          }
          if (_state.initError != null) {
            return Scaffold(
              body: Center(
                child: Padding(
                  padding: const EdgeInsets.all(24),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const Icon(Icons.error_outline, size: 42, color: Colors.redAccent),
                      const SizedBox(height: 12),
                      Text('核心启动失败：${_state.initError}', textAlign: TextAlign.center),
                      const SizedBox(height: 16),
                      FilledButton(
                        onPressed: () => _state.bootstrap(),
                        child: const Text('重试'),
                      ),
                    ],
                  ),
                ),
              ),
            );
          }

          final pages = [
            DomainsScreen(
              state: _state,
              onOpenShareUrl: (url) => _openLinkPreviewDialog(initialUrl: url),
            ),
            MySharesScreen(state: _state),
            TransfersScreen(state: _state),
            LanScreen(state: _state),
            SettingsScreen(state: _state),
          ];

          const destinations = [
            NavigationDestination(icon: Icon(Icons.hub_outlined), selectedIcon: Icon(Icons.hub), label: '域与发现'),
            NavigationDestination(icon: Icon(Icons.folder_shared_outlined), selectedIcon: Icon(Icons.folder_shared), label: '我的分享'),
            NavigationDestination(icon: Icon(Icons.swap_vert), label: '传输队列'),
            NavigationDestination(icon: Icon(Icons.wifi_tethering), label: '局域网直连'),
            NavigationDestination(icon: Icon(Icons.settings_outlined), selectedIcon: Icon(Icons.settings), label: '设置'),
          ];

          return LayoutBuilder(
            builder: (context, constraints) {
              final wide = constraints.maxWidth >= 760;
              return Scaffold(
                appBar: AppBar(
                  title: const Text('multi-share'),
                  actions: [
                    IconButton(
                      tooltip: '打开分享链接',
                      onPressed: () => _openLinkPreviewDialog(),
                      icon: const Icon(Icons.link),
                    ),
                    Padding(
                      padding: const EdgeInsets.only(right: 12),
                      child: FilledButton.icon(
                        onPressed: () => _openPublishDialog(),
                        icon: const Icon(Icons.upload_file),
                        label: const Text('发布分享'),
                      ),
                    ),
                  ],
                ),
                body: wide
                    ? Row(
                        children: [
                          NavigationRail(
                            selectedIndex: _selectedIndex,
                            onDestinationSelected: (i) => setState(() => _selectedIndex = i),
                            labelType: NavigationRailLabelType.all,
                            destinations: const [
                              NavigationRailDestination(icon: Icon(Icons.hub_outlined), selectedIcon: Icon(Icons.hub), label: Text('域与发现')),
                              NavigationRailDestination(icon: Icon(Icons.folder_shared_outlined), selectedIcon: Icon(Icons.folder_shared), label: Text('我的分享')),
                              NavigationRailDestination(icon: Icon(Icons.swap_vert), label: Text('传输队列')),
                              NavigationRailDestination(icon: Icon(Icons.wifi_tethering), label: Text('局域网')),
                              NavigationRailDestination(icon: Icon(Icons.settings_outlined), selectedIcon: Icon(Icons.settings), label: Text('设置')),
                            ],
                          ),
                          const VerticalDivider(width: 1),
                          Expanded(child: pages[_selectedIndex]),
                        ],
                      )
                    : pages[_selectedIndex],
                bottomNavigationBar: wide
                    ? null
                    : NavigationBar(
                        selectedIndex: _selectedIndex,
                        onDestinationSelected: (i) => setState(() => _selectedIndex = i),
                        destinations: destinations,
                      ),
              );
            },
          );
        },
      ),
    );
  }
}
