import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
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
  String defaultDownloadDir = '';
  bool wakelockEnabled = false;
  Uri? pendingDeepLink;
  StreamSubscription<String>? _sseSub;

  AppState({required this.bridge, required this.platform});

  bool get hasActiveFileSharing => shares.any(
        (s) => s.status == 'active' && s.kind != 'text',
      );

  Future<void> bootstrap() async {
    initializing = true;
    initError = null;
    notifyListeners();
    try {
      final dlDir = await _resolveDownloadDir();
      defaultDownloadDir = dlDir;

      final hs = await bridge.start();
      api = LocalApiClient(port: hs.port, token: hs.token);
      await refreshAll();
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
    _sseSub?.cancel();
    final client = api;
    if (client == null) return;
    _sseSub = client.subscribeEvents().listen(
      (evt) {
        if (evt != 'ready') {
          unawaited(refreshAll());
        }
      },
      onError: (_) {},
    );
  }

  Future<void> refreshAll() async {
    final client = api;
    if (client == null) return;
    try {
      final results = await Future.wait([
        client.getStatus(),
        client.listDomains(),
        client.listShares(),
        client.listTransfers(),
      ]);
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
  }

  void setDefaultDownloadDir(String dir) {
    defaultDownloadDir = dir;
    notifyListeners();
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
    await _sseSub?.cancel();
    await api?.shutdown();
    api?.dispose();
    await bridge.stop();
  }

  @override
  void dispose() {
    _sseSub?.cancel();
    api?.dispose();
    super.dispose();
  }
}
