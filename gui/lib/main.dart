import 'dart:async';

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
import 'theme/app_theme.dart';
import 'widgets/link_preview_dialog.dart';
import 'widgets/publish_dialog.dart';
import 'widgets/ui_kit.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(const MultiShareApp());
}

class MultiShareApp extends StatefulWidget {
  const MultiShareApp({super.key});

  @override
  State<MultiShareApp> createState() => _MultiShareAppState();
}

class _NavItemData {
  final IconData icon;
  final IconData selectedIcon;
  final String label;
  final String shortLabel;
  final int badgeCount;
  final bool hasAlert;

  const _NavItemData({
    required this.icon,
    required this.selectedIcon,
    required this.label,
    required this.shortLabel,
    this.badgeCount = 0,
    this.hasAlert = false,
  });
}

class _MultiShareAppState extends State<MultiShareApp> {
  final PlatformService _platform = PlatformService();
  late final AppState _state = AppState(
    bridge: CoreBridge(),
    platform: _platform,
  );
  final GlobalKey<NavigatorState> _navKey = GlobalKey<NavigatorState>();
  int _selectedIndex = 0;
  bool _quitting = false;

  Future<void> _quitApp() async {
    if (_quitting) return;
    _quitting = true;
    try {
      await _state.shutdown().timeout(const Duration(seconds: 5));
    } catch (_) {}
    await _platform.forceDestroyWindow();
  }

  Future<void> _confirmAndQuit(BuildContext context) async {
    final hasBusyWork = _state.hasActiveFileSharing || _state.hasActiveTransfers;
    final ok = await showDialog<bool>(
      context: context,
      builder: (dctx) => AlertDialog(
        title: const Row(
          children: [
            Icon(Icons.power_settings_new_rounded, size: 22),
            SizedBox(width: 10),
            Text('退出 multi-share'),
          ],
        ),
        content: Text(
          hasBusyWork
              ? '当前存在活跃分享或进行中的传输任务，退出将停止本地核心并中断后台做种，确定要彻底退出吗？'
              : '退出后将停止本地核心与系统托盘后台服务，确定要彻底退出吗？',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dctx).pop(false),
            child: const Text('取消'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: AppColors.of(dctx).danger),
            onPressed: () => Navigator.of(dctx).pop(true),
            child: const Text('确认退出'),
          ),
        ],
      ),
    );
    if (ok == true) {
      await _quitApp();
    }
  }

  @override
  void initState() {
    super.initState();
    _platform.onShowWindow = () => _platform.showMainWindow();
    _platform.onWindowFocused = () {
      unawaited(_state.refreshAutostartStatus());
      unawaited(_state.refreshAll());
    };
    _platform.onQuickShareClipboard = () async {
      final data = await Clipboard.getData(Clipboard.kTextPlain);
      if (data?.text != null && data!.text!.isNotEmpty) {
        _openPublishDialog(initialText: data.text!);
      } else {
        _openPublishDialog();
      }
    };
    _platform.onOpenLinkDialog = () => _openLinkPreviewDialog();
    _platform.onQuitApp = _quitApp;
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
        title: const Row(
          children: [
            Icon(Icons.group_add_rounded, size: 22),
            SizedBox(width: 10),
            Text('通过深链加入域'),
          ],
        ),
        content: SizedBox(
          width: 420,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: srvCtrl,
                decoration: const InputDecoration(
                  labelText: '服务端地址（留空使用已添加的首个服务端）',
                  hintText: 'https://share.example.com',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: domCtrl,
                decoration: const InputDecoration(
                  labelText: '域名称',
                  hintText: '例如 team-work',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: pwdCtrl,
                obscureText: true,
                decoration: const InputDecoration(
                  labelText: '域密码（留空表示无密码域）',
                ),
              ),
            ],
          ),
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
    final req = await showDialog<LinkDownloadRequest>(
      context: ctx,
      builder: (_) => LinkPreviewDialog(
        initialUrl: initialUrl,
        defaultOutputDir: _state.defaultDownloadDir,
        closeOnConfirm: true,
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
      ),
    );
    if (req == null || !mounted) return;
    // 关闭弹窗后立即切到「传输队列」页，并在后台发起下载
    setState(() => _selectedIndex = 2);
    unawaited(_runBackgroundDownload(req));
  }

  Future<void> _runBackgroundDownload(LinkDownloadRequest req) async {
    final api = _state.api;
    if (api == null) return;
    void showSnack(String msg, {Duration duration = const Duration(seconds: 4)}) {
      if (!mounted) return;
      final navCtx = _navKey.currentContext;
      if (navCtx == null || !navCtx.mounted) return;
      ScaffoldMessenger.maybeOf(navCtx)?.showSnackBar(
        SnackBar(content: Text(msg), duration: duration),
      );
    }

    try {
      final r = await api.downloadLink(
        rawUrl: req.rawUrl,
        outputDir: req.outputDir,
        passcode: req.passcode,
        domainName: req.domainName,
        domainPassword: req.domainPassword,
        fileIndex: req.fileIndex,
        zipMode: req.zipMode,
      );
      await _state.refreshAll();
      showSnack('下载完成（链路：${transportLabel(r.transportMode)}）：${r.savePath}');
    } catch (e) {
      await _state.refreshAll();
      showSnack('下载失败：$e', duration: const Duration(seconds: 5));
    }
  }

  List<_NavItemData> _buildNavItems() {
    final activeTransfers = _state.transfers
        .where((t) => t.status == 'running' || t.status == 'connecting')
        .length;
    final hasShareAlert = _state.shares.any(
      (s) =>
          s.status == 'source_missing' ||
          s.status == 'source_modified' ||
          _state.iosStaleShareIds.contains(s.shareId),
    );
    return [
      _NavItemData(
        icon: Icons.hub_outlined,
        selectedIcon: Icons.hub_rounded,
        label: '域与发现',
        shortLabel: '发现',
        badgeCount: _state.domains.length,
      ),
      _NavItemData(
        icon: Icons.folder_shared_outlined,
        selectedIcon: Icons.folder_shared_rounded,
        label: '我的分享',
        shortLabel: '分享',
        badgeCount: _state.shares.length,
        hasAlert: hasShareAlert,
      ),
      _NavItemData(
        icon: Icons.swap_vert_rounded,
        selectedIcon: Icons.swap_vert_circle_rounded,
        label: '传输队列',
        shortLabel: '传输',
        badgeCount: activeTransfers,
      ),
      const _NavItemData(
        icon: Icons.wifi_tethering_outlined,
        selectedIcon: Icons.wifi_tethering_rounded,
        label: '局域网直连',
        shortLabel: '局域网',
      ),
      const _NavItemData(
        icon: Icons.settings_outlined,
        selectedIcon: Icons.settings_rounded,
        label: '设置',
        shortLabel: '设置',
      ),
    ];
  }

  Widget _buildSidebar(BuildContext context, List<_NavItemData> navItems) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final st = _state.status;
    final servers = st?.servers ?? const <ServerStatus>[];
    final onlineCount = servers.where((s) => s.connected).length;
    final isDark = Theme.of(context).brightness == Brightness.dark;

    return Container(
      width: 242,
      decoration: BoxDecoration(
        color: c.sidebar,
        border: Border(right: BorderSide(color: c.border)),
      ),
      child: SafeArea(
        right: false,
        child: Column(
          children: [
            // 品牌头
            Padding(
              padding: const EdgeInsets.fromLTRB(18, 18, 16, 14),
              child: Row(
                children: [
                  const AppBrandIcon(size: 34),
                  const SizedBox(width: 11),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          'multi-share',
                          style: textTheme.titleMedium?.copyWith(letterSpacing: -0.2),
                          overflow: TextOverflow.ellipsis,
                        ),
                        Text(
                          st?.version.isNotEmpty == true ? 'v${st!.version}' : '跨平台分享',
                          style: textTheme.labelSmall?.copyWith(color: c.textMuted),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),

            // 快捷主操作区
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  FilledButton.icon(
                    onPressed: () => _openPublishDialog(),
                    icon: const Icon(Icons.add_rounded, size: 19),
                    label: const Text('发布分享'),
                  ),
                  const SizedBox(height: 8),
                  OutlinedButton.icon(
                    onPressed: () => _openLinkPreviewDialog(),
                    icon: const Icon(Icons.link_rounded, size: 17),
                    label: const Text('打开分享链接'),
                  ),
                ],
              ),
            ),

            const SizedBox(height: 16),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 14),
              child: Divider(color: c.border),
            ),
            const SizedBox(height: 10),

            // 导航菜单
            Expanded(
              child: ListView.builder(
                padding: const EdgeInsets.symmetric(horizontal: 10),
                itemCount: navItems.length,
                itemBuilder: (ctx, i) {
                  final item = navItems[i];
                  final selected = i == _selectedIndex;
                  return Padding(
                    padding: const EdgeInsets.only(bottom: 3),
                    child: Material(
                      color: selected ? c.primary.withValues(alpha: isDark ? 0.18 : 0.12) : Colors.transparent,
                      borderRadius: BorderRadius.circular(10),
                      child: InkWell(
                        borderRadius: BorderRadius.circular(10),
                        onTap: () => setState(() => _selectedIndex = i),
                        child: Padding(
                          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                          child: Row(
                            children: [
                              Icon(
                                selected ? item.selectedIcon : item.icon,
                                size: 20,
                                color: selected ? c.accent : c.textSecondary,
                              ),
                              const SizedBox(width: 11),
                              Expanded(
                                child: Text(
                                  item.label,
                                  style: textTheme.labelLarge?.copyWith(
                                    color: selected ? c.textPrimary : c.textSecondary,
                                    fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
                                  ),
                                ),
                              ),
                              if (item.hasAlert)
                                Container(
                                  width: 8,
                                  height: 8,
                                  margin: const EdgeInsets.only(right: 6),
                                  decoration: BoxDecoration(color: c.danger, shape: BoxShape.circle),
                                ),
                              if (item.badgeCount > 0)
                                Container(
                                  padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1.5),
                                  decoration: BoxDecoration(
                                    color: selected ? c.accent.withValues(alpha: 0.20) : c.surfaceRecessed,
                                    borderRadius: BorderRadius.circular(999),
                                    border: Border.all(
                                      color: selected ? c.accent.withValues(alpha: 0.35) : c.border,
                                    ),
                                  ),
                                  child: Text(
                                    '${item.badgeCount}',
                                    style: AppTypography.tabular(
                                      textTheme.labelSmall!.copyWith(
                                        color: selected ? c.accent : c.textSecondary,
                                        fontWeight: FontWeight.w600,
                                      ),
                                    ),
                                  ),
                                ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  );
                },
              ),
            ),

            // 底部节点状态 & 主题切换卡
            Padding(
              padding: const EdgeInsets.fromLTRB(12, 10, 12, 12),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Container(
                    padding: const EdgeInsets.all(12),
                    decoration: BoxDecoration(
                      color: c.surface,
                      borderRadius: BorderRadius.circular(12),
                      border: Border.all(color: c.border),
                    ),
                    child: Row(
                      children: [
                        Container(
                          width: 8,
                          height: 8,
                          decoration: BoxDecoration(
                            shape: BoxShape.circle,
                            color: onlineCount > 0 ? c.success : (servers.isEmpty ? c.textMuted : c.warning),
                          ),
                        ),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                st?.nickname.isNotEmpty == true ? st!.nickname : '本机节点',
                                style: textTheme.labelMedium?.copyWith(
                                  color: c.textPrimary,
                                  fontWeight: FontWeight.w600,
                                ),
                                overflow: TextOverflow.ellipsis,
                              ),
                              const SizedBox(height: 1),
                              Text(
                                servers.isEmpty ? '未配置服务端' : '$onlineCount/${servers.length} 服务端在线',
                                style: AppTypography.tabular(
                                  textTheme.labelSmall!.copyWith(color: c.textMuted),
                                ),
                              ),
                            ],
                          ),
                        ),
                        IconButton(
                          tooltip: isDark ? '切换浅色主题' : '切换深色主题',
                          visualDensity: VisualDensity.compact,
                          onPressed: () => _state.toggleThemeBrightness(Theme.of(context).brightness),
                          icon: Icon(
                            isDark ? Icons.light_mode_outlined : Icons.dark_mode_outlined,
                            size: 18,
                          ),
                        ),
                      ],
                    ),
                  ),
                  if (_platform.isDesktop) ...[
                    const SizedBox(height: 8),
                    OutlinedButton.icon(
                      key: const Key('btn_sidebar_quit'),
                      style: OutlinedButton.styleFrom(
                        foregroundColor: c.dangerText,
                        side: BorderSide(color: c.danger.withValues(alpha: 0.35)),
                        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
                      ),
                      onPressed: () => _confirmAndQuit(context),
                      icon: const Icon(Icons.power_settings_new_rounded, size: 17),
                      label: const Text('退出应用'),
                    ),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildSplash(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    return Scaffold(
      body: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const AppBrandIcon(size: 64),
            const SizedBox(height: 18),
            Text('multi-share', style: textTheme.headlineSmall),
            const SizedBox(height: 8),
            Text('正在启动本地安全核心…', style: textTheme.bodySmall?.copyWith(color: c.textSecondary)),
            const SizedBox(height: 20),
            const SizedBox(
              width: 24,
              height: 24,
              child: CircularProgressIndicator(strokeWidth: 2.5),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildInitError(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    return Scaffold(
      body: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 440),
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: SectionCard(
              padding: const EdgeInsets.all(24),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(
                    width: 52,
                    height: 52,
                    decoration: BoxDecoration(
                      color: c.dangerSoft,
                      borderRadius: BorderRadius.circular(14),
                    ),
                    child: Icon(Icons.error_outline_rounded, size: 28, color: c.dangerText),
                  ),
                  const SizedBox(height: 14),
                  Text('本地核心启动失败', style: textTheme.titleLarge),
                  const SizedBox(height: 8),
                  SelectableText(
                    _state.initError ?? '未知错误',
                    textAlign: TextAlign.center,
                    style: textTheme.bodySmall?.copyWith(color: c.dangerText),
                  ),
                  const SizedBox(height: 20),
                  Wrap(
                    spacing: 10,
                    runSpacing: 10,
                    alignment: WrapAlignment.center,
                    children: [
                      FilledButton.icon(
                        onPressed: () => _state.bootstrap(),
                        icon: const Icon(Icons.refresh_rounded, size: 18),
                        label: const Text('重新启动核心'),
                      ),
                      if (_platform.isDesktop)
                        OutlinedButton.icon(
                          key: const Key('btn_error_quit'),
                          onPressed: _quitApp,
                          icon: const Icon(Icons.power_settings_new_rounded, size: 18),
                          label: const Text('退出应用'),
                        ),
                    ],
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: _state,
      builder: (context, _) {
        return MaterialApp(
          navigatorKey: _navKey,
          title: 'multi-share',
          debugShowCheckedModeBanner: false,
          theme: AppTheme.light(),
          darkTheme: AppTheme.dark(),
          themeMode: _state.themeMode,
          home: Builder(
            builder: (ctx) {
              if (_state.initializing) return _buildSplash(ctx);
              if (_state.initError != null) return _buildInitError(ctx);

              final pages = [
                DomainsScreen(
                  state: _state,
                  onOpenShareUrl: (url) => _openLinkPreviewDialog(initialUrl: url),
                ),
                MySharesScreen(
                  state: _state,
                  onPublish: () => _openPublishDialog(),
                ),
                TransfersScreen(state: _state),
                LanScreen(state: _state),
                SettingsScreen(
                  state: _state,
                  onQuitApp: () => _confirmAndQuit(ctx),
                ),
              ];

              final navItems = _buildNavItems();
              final c = AppColors.of(ctx);
              final isDark = Theme.of(ctx).brightness == Brightness.dark;

              return LayoutBuilder(
                builder: (context, constraints) {
                  final isDesktop = constraints.maxWidth >= 860;
                  final isTablet = !isDesktop && constraints.maxWidth >= 640;

                  if (isDesktop) {
                    return Scaffold(
                      body: Row(
                        children: [
                          _buildSidebar(ctx, navItems),
                          Expanded(child: pages[_selectedIndex]),
                        ],
                      ),
                    );
                  }

                  return Scaffold(
                    appBar: AppBar(
                      titleSpacing: 16,
                      title: const Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          AppBrandIcon(size: 26),
                          SizedBox(width: 10),
                          Text('multi-share'),
                        ],
                      ),
                      actions: [
                        IconButton(
                          tooltip: isDark ? '切换浅色主题' : '切换深色主题',
                          onPressed: () => _state.toggleThemeBrightness(Theme.of(ctx).brightness),
                          icon: Icon(isDark ? Icons.light_mode_outlined : Icons.dark_mode_outlined, size: 20),
                        ),
                        IconButton(
                          tooltip: '打开分享链接',
                          onPressed: () => _openLinkPreviewDialog(),
                          icon: const Icon(Icons.link_rounded),
                        ),
                        if (_platform.isDesktop)
                          IconButton(
                            key: const Key('btn_appbar_quit'),
                            tooltip: '退出 multi-share',
                            onPressed: () => _confirmAndQuit(ctx),
                            icon: Icon(
                              Icons.power_settings_new_rounded,
                              size: 20,
                              color: c.dangerText,
                            ),
                          ),
                        Padding(
                          padding: const EdgeInsets.only(right: 12, left: 4),
                          child: FilledButton.icon(
                            onPressed: () => _openPublishDialog(),
                            icon: const Icon(Icons.add_rounded, size: 18),
                            label: const Text('发布'),
                          ),
                        ),
                      ],
                    ),
                    body: isTablet
                        ? Row(
                            children: [
                              NavigationRail(
                                selectedIndex: _selectedIndex,
                                onDestinationSelected: (i) => setState(() => _selectedIndex = i),
                                labelType: NavigationRailLabelType.all,
                                destinations: [
                                  for (final item in navItems)
                                    NavigationRailDestination(
                                      icon: Icon(item.icon),
                                      selectedIcon: Icon(item.selectedIcon),
                                      label: Text(item.shortLabel),
                                    ),
                                ],
                              ),
                              VerticalDivider(width: 1, color: c.border),
                              Expanded(child: pages[_selectedIndex]),
                            ],
                          )
                        : pages[_selectedIndex],
                    bottomNavigationBar: isTablet
                        ? null
                        : NavigationBar(
                            selectedIndex: _selectedIndex,
                            onDestinationSelected: (i) => setState(() => _selectedIndex = i),
                            destinations: [
                              for (final item in navItems)
                                NavigationDestination(
                                  icon: Icon(item.icon),
                                  selectedIcon: Icon(item.selectedIcon),
                                  label: item.shortLabel,
                                ),
                            ],
                          ),
                  );
                },
              );
            },
          ),
        );
      },
    );
  }
}
