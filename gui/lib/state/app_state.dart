import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:path_provider/path_provider.dart';

import '../models/models.dart';
import '../services/core_bridge.dart';
import '../services/local_api_client.dart';
import '../services/platform_service.dart';

/// 全局应用状态管理器：连接受管/内嵌 Go 核心并订阅 /local/v1/events SSE 实时刷新。
class AppState extends ChangeNotifier {
  final CoreBridge bridge;
  final PlatformService platform;
  LocalApiClient? api;

  bool initializing = true;
  String? initError;
  AppStatus? status;
  List<DomainView> domains = [];
  List<LocalShare> shares = [];
  List<TransferTask> transfers = [];
  List<LanPeer> lanPeers = [];
  int lanPort = 0;
  Set<String> iosStaleShareIds = {};
  String defaultDownloadDir = '';
  bool wakelockEnabled = false;
  bool minimizeToTrayOnClose = true;
  AutostartStatus? autostartStatus;
  bool autostartBusy = false;
  ThemeMode themeMode = ThemeMode.dark;
  Uri? pendingDeepLink;
  StreamSubscription<String>? _sseSub;
  Timer? _sseReconnectTimer;
  int _sseRetryCount = 0;
  bool _sseConnectedOnce = false;
  bool _refreshing = false;
  bool _refreshQueued = false;
  bool _disposed = false;

  AppState({required this.bridge, required this.platform}) {
    platform.minimizeToTrayOnClose = minimizeToTrayOnClose;
  }

  bool get autostartEnabled => autostartStatus?.enabled ?? false;

  bool get hasActiveFileSharing => shares.any(
        (s) => s.status == 'active' && s.kind != 'text',
      );

  bool get hasActiveTransfers => transfers.any(
        (t) => t.status == 'running' || t.status == 'connecting',
      );

  Future<void> bootstrap() async {
    initializing = true;
    initError = null;
    notifyListeners();
    try {
      await _loadGuiPrefs();
      if (platform.isDesktop) {
        await refreshAutostartStatus();
      }
      final dlDir = await _resolveDownloadDir();
      defaultDownloadDir = dlDir;

      final hs = await bridge.start();
      api = LocalApiClient(port: hs.port, token: hs.token);
      await refreshAll();
      if (platform.isIOS) {
        await verifyIOSBookmarks();
      }
      _startEventStream();
    } catch (e) {
      initError = e.toString();
    } finally {
      initializing = false;
      notifyListeners();
    }
  }

  Future<String> _resolveDownloadDir() async {
    try {
      final d = await getDownloadsDirectory();
      if (d != null) return d.path;
    } catch (_) {}
    try {
      final d = await getApplicationDocumentsDirectory();
      return d.path;
    } catch (_) {
      return Directory.current.path;
    }
  }

  void _startEventStream() {
    _sseReconnectTimer?.cancel();
    _sseReconnectTimer = null;
    _sseSub?.cancel();
    final client = api;
    if (client == null || _disposed) return;
    _sseSub = client.subscribeEvents().listen(
      (evt) {
        _sseRetryCount = 0;
        if (evt == 'ready') {
          if (_sseConnectedOnce) {
            unawaited(refreshAll());
          }
          _sseConnectedOnce = true;
          return;
        }
        unawaited(refreshAll());
      },
      onError: (_) {
        _scheduleEventReconnect();
      },
      onDone: () {
        _scheduleEventReconnect();
      },
    );
  }

  void _scheduleEventReconnect() {
    if (_disposed || api == null) return;
    _sseReconnectTimer?.cancel();
    final delaySec = (_sseRetryCount < 3) ? (1 << _sseRetryCount) : 5;
    _sseRetryCount++;
    _sseReconnectTimer = Timer(Duration(seconds: delaySec), () {
      if (!_disposed && api != null) {
        _startEventStream();
      }
    });
  }

  Future<void> refreshAll() async {
    final client = api;
    if (client == null || _disposed) return;
    if (_refreshing) {
      _refreshQueued = true;
      return;
    }
    _refreshing = true;
    try {
      do {
        _refreshQueued = false;
        try {
          final results = await Future.wait([
            client.getStatus(),
            client.listDomains(),
            client.listShares(),
            client.listTransfers(),
          ]);
          if (_disposed || api != client) return;
          status = results[0] as AppStatus;
          domains = results[1] as List<DomainView>;
          shares = results[2] as List<LocalShare>;
          transfers = results[3] as List<TransferTask>;

          // Android 存在活跃文件分享或进行中传输时自动保持前台通知服务
          if (platform.isAndroid) {
            final activeTransfers = transfers.where((t) => t.status == 'running' || t.status == 'connecting').length;
            final activeFiles = shares.where((s) => s.status == 'active' && s.kind != 'text').length;
            await platform.setAndroidForegroundService(
              enabled: activeFiles > 0 || activeTransfers > 0,
              text: '活跃分享: $activeFiles，进行中传输: $activeTransfers',
            );
          }
          notifyListeners();
        } catch (_) {}
      } while (_refreshQueued && !_disposed && api == client);
    } finally {
      _refreshing = false;
    }
  }

  Future<void> refreshLanPeers() async {
    final client = api;
    if (client == null) return;
    try {
      final res = await client.listLanPeers();
      lanPort = res.lanPort;
      lanPeers = res.peers;
      notifyListeners();
    } catch (_) {}
  }

  Future<File> _iosBookmarkFile() async {
    final dir = await getApplicationSupportDirectory();
    return File('${dir.path}${Platform.pathSeparator}ios_bookmarks.json');
  }

  Future<Map<String, List<String>>> _loadIOSBookmarks() async {
    try {
      final f = await _iosBookmarkFile();
      if (!await f.exists()) return {};
      final raw = jsonDecode(await f.readAsString()) as Map<String, dynamic>;
      return raw.map((k, v) => MapEntry(k, (v as List).cast<String>()));
    } catch (_) {
      return {};
    }
  }

  /// iOS 端持久化已选文件的 Security-Scoped Bookmarks，重启后自动校验失效状态。
  Future<void> persistIOSBookmarksForShare(String shareId, List<String> paths) async {
    if (!platform.isIOS || paths.isEmpty) return;
    final bookmarks = <String>[];
    for (final p in paths) {
      final bm = await platform.saveIOSSecurityBookmark(p);
      if (bm != null && bm.isNotEmpty) {
        bookmarks.add(bm);
      }
    }
    if (bookmarks.isEmpty) return;
    final store = await _loadIOSBookmarks();
    store[shareId] = bookmarks;
    try {
      final f = await _iosBookmarkFile();
      await f.writeAsString(jsonEncode(store));
      iosStaleShareIds.remove(shareId);
      notifyListeners();
    } catch (_) {}
  }

  Future<void> verifyIOSBookmarks() async {
    if (!platform.isIOS) return;
    final store = await _loadIOSBookmarks();
    final stale = <String>{};
    for (final entry in store.entries) {
      for (final bm in entry.value) {
        final res = await platform.resolveIOSSecurityBookmark(bm);
        if (res == null || res.stale) {
          stale.add(entry.key);
          break;
        }
      }
    }
    iosStaleShareIds = stale;
    notifyListeners();
  }

  Future<File> _guiPrefsFile() async {
    final dir = await getApplicationSupportDirectory();
    return File('${dir.path}${Platform.pathSeparator}gui_prefs.json');
  }

  Future<void> _loadGuiPrefs() async {
    try {
      final f = await _guiPrefsFile();
      if (!await f.exists()) return;
      final raw = jsonDecode(await f.readAsString());
      if (raw is Map<String, dynamic>) {
        final v = raw['minimize_to_tray_on_close'];
        if (v is bool) {
          minimizeToTrayOnClose = v;
          platform.minimizeToTrayOnClose = v;
        }
      }
    } catch (_) {}
  }

  Future<void> _saveGuiPrefs() async {
    try {
      final f = await _guiPrefsFile();
      if (!await f.parent.exists()) {
        await f.parent.create(recursive: true);
      }
      await f.writeAsString(jsonEncode({
        'minimize_to_tray_on_close': minimizeToTrayOnClose,
      }));
    } catch (_) {}
  }

  void setMinimizeToTrayOnClose(bool value) {
    if (minimizeToTrayOnClose == value) return;
    minimizeToTrayOnClose = value;
    platform.minimizeToTrayOnClose = value;
    notifyListeners();
    unawaited(_saveGuiPrefs());
  }

  /// 从操作系统实时查询真实开机自启动状态，确保界面按钮与系统实际配置一致。
  Future<void> refreshAutostartStatus() async {
    if (!platform.isDesktop) return;
    try {
      final st = await platform.queryAutostartStatus();
      autostartStatus = st;
      notifyListeners();
    } catch (_) {}
  }

  /// 切换开机自启动并回读系统真实状态，防止出现界面状态与系统实际配置脱节。
  Future<({bool ok, AutostartStatus? status, String? error})> setAutostartEnabled(bool target) async {
    if (!platform.isDesktop) {
      return (ok: false, status: autostartStatus, error: '当前平台不支持开机自启动');
    }
    autostartBusy = true;
    notifyListeners();
    try {
      final actual = await platform.setAutostartEnabled(target);
      autostartStatus = actual;
      final ok = actual.enabled == target;
      final err = ok
          ? null
          : (actual.detail.isNotEmpty ? actual.detail : '开机自启动状态未能按预期生效，请检查系统权限或启动项管理');
      return (ok: ok, status: actual, error: err);
    } catch (e) {
      try {
        autostartStatus = await platform.queryAutostartStatus();
      } catch (_) {}
      return (ok: false, status: autostartStatus, error: e.toString());
    } finally {
      autostartBusy = false;
      notifyListeners();
    }
  }

  void setDefaultDownloadDir(String dir) {
    defaultDownloadDir = dir;
    notifyListeners();
  }

  void setThemeMode(ThemeMode mode) {
    if (themeMode == mode) return;
    themeMode = mode;
    notifyListeners();
  }

  void toggleThemeBrightness(Brightness currentBrightness) {
    setThemeMode(currentBrightness == Brightness.dark ? ThemeMode.light : ThemeMode.dark);
  }

  Future<void> toggleWakelock(bool enable) async {
    wakelockEnabled = enable;
    await platform.setWakelock(enable);
    notifyListeners();
  }

  void queueDeepLink(Uri uri) {
    pendingDeepLink = uri;
    notifyListeners();
  }

  Uri? consumeDeepLink() {
    final u = pendingDeepLink;
    pendingDeepLink = null;
    return u;
  }

  Future<void> shutdown() async {
    _disposed = true;
    _sseReconnectTimer?.cancel();
    _sseReconnectTimer = null;
    final sse = _sseSub;
    _sseSub = null;
    final client = api;
    api = null;
    if (sse != null) {
      try {
        await sse.cancel().timeout(const Duration(seconds: 1));
      } catch (_) {}
    }
    if (client != null) {
      await client.shutdown();
      client.dispose();
    }
    try {
      await bridge.stop().timeout(const Duration(seconds: 4));
    } catch (_) {}
  }

  @override
  void dispose() {
    _disposed = true;
    _sseReconnectTimer?.cancel();
    _sseReconnectTimer = null;
    _sseSub?.cancel();
    api?.dispose();
    super.dispose();
  }
}
