import 'dart:async';
import 'dart:convert';

import 'package:http/http.dart' as http;

import '../models/models.dart';

/// 保留机器错误码与标准中文文案的本地 RPC 异常。
class ApiException implements Exception {
  final String code;
  final String message;

  const ApiException(this.code, this.message);

  @override
  String toString() => '错误 [$code]: $message';
}

/// 封装与 mshare-core（桌面子进程 / 移动 gomobile）通信的 /local/v1/* 客户端。
class LocalApiClient {
  final int port;
  final String token;
  final http.Client _http = http.Client();

  LocalApiClient({required this.port, required this.token});

  String get _base => 'http://127.0.0.1:$port';

  Map<String, String> get _headers => {
        'Authorization': 'Bearer $token',
        'Content-Type': 'application/json; charset=utf-8',
      };

  Future<Map<String, dynamic>> _request(
    String method,
    String path, {
    Map<String, dynamic>? body,
  }) async {
    final uri = Uri.parse('$_base$path');
    late http.Response res;
    switch (method) {
      case 'GET':
        res = await _http.get(uri, headers: _headers);
        break;
      case 'POST':
        res = await _http.post(uri, headers: _headers, body: body != null ? jsonEncode(body) : null);
        break;
      case 'PUT':
        res = await _http.put(uri, headers: _headers, body: body != null ? jsonEncode(body) : null);
        break;
      case 'PATCH':
        res = await _http.patch(uri, headers: _headers, body: body != null ? jsonEncode(body) : null);
        break;
      case 'DELETE':
        res = await _http.delete(uri, headers: _headers);
        break;
      default:
        throw UnsupportedError('不支持的 HTTP 方法: $method');
    }
    final decoded = res.body.isEmpty
        ? <String, dynamic>{}
        : jsonDecode(utf8.decode(res.bodyBytes)) as Map<String, dynamic>;
    if (res.statusCode >= 400) {
      final err = decoded['error'] as Map<String, dynamic>?;
      throw ApiException(
        (err?['code'] ?? 'ERR_BAD_REQUEST') as String,
        (err?['message'] ?? '请求失败 (${res.statusCode})') as String,
      );
    }
    return decoded;
  }

  Future<AppStatus> getStatus() async {
    final j = await _request('GET', '/local/v1/status');
    return AppStatus.fromJson(j);
  }

  Future<void> updateNickname(String nickname) async {
    await _request('PATCH', '/local/v1/settings', body: {'nickname': nickname});
  }

  Future<List<ServerStatus>> listServers() async {
    final j = await _request('GET', '/local/v1/servers');
    return ((j['servers'] as List?) ?? const [])
        .map((e) => ServerStatus.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  Future<void> addServer({required String url, String name = '', String token = ''}) async {
    await _request('POST', '/local/v1/servers', body: {
      'url': url,
      'name': name,
      'token': token,
    });
  }

  Future<void> removeServer(String idOrName, {bool deleteOrphanShares = false}) async {
    final q = StringBuffer('id=${Uri.encodeQueryComponent(idOrName)}');
    if (deleteOrphanShares) {
      q.write('&delete_orphan_shares=true');
    }
    await _request('DELETE', '/local/v1/servers?$q');
  }

  Future<List<DomainView>> listDomains() async {
    final j = await _request('GET', '/local/v1/domains');
    return ((j['domains'] as List?) ?? const [])
        .map((e) => DomainView.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  Future<void> joinDomain({
    required String server,
    required String domain,
    String password = '',
  }) async {
    await _request('POST', '/local/v1/domains', body: {
      'server': server,
      'domain': domain,
      'password': password,
    });
  }

  Future<void> leaveDomain({required String server, required String domain}) async {
    await _request(
      'DELETE',
      '/local/v1/domains?server=${Uri.encodeQueryComponent(server)}&domain=${Uri.encodeQueryComponent(domain)}',
    );
  }

  Future<List<LocalShare>> listShares({String status = 'all'}) async {
    final j = await _request('GET', '/local/v1/shares?status=$status');
    return ((j['shares'] as List?) ?? const [])
        .map((e) => LocalShare.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  Future<PublishResult> publishShare(PublishOptions opts) async {
    final j = await _request('POST', '/local/v1/shares', body: opts.toJson());
    return PublishResult.fromJson(j);
  }

  Future<void> updateShare(UpdateShareOptions opts) async {
    await _request('PUT', '/local/v1/shares', body: opts.toJson());
  }

  Future<({List<ShareURL> urls, bool rebuilt})> renewShare({
    required String shareId,
    required String ttlPreset,
    bool resetDownloads = true,
  }) async {
    final j = await _request('PATCH', '/local/v1/shares', body: {
      'share_id': shareId,
      'ttl_preset': ttlPreset,
      'reset_downloads': resetDownloads,
    });
    final urls = ((j['urls'] as List?) ?? const [])
        .map((e) => ShareURL.fromJson(e as Map<String, dynamic>))
        .toList();
    return (urls: urls, rebuilt: (j['rebuilt'] ?? false) as bool);
  }

  Future<void> deleteShare(String shareId) async {
    await _request('DELETE', '/local/v1/shares?share_id=${Uri.encodeQueryComponent(shareId)}');
  }

  Future<void> rebindShareSource(String shareId, List<String> paths) async {
    await _request('POST', '/local/v1/shares/rebind', body: {
      'share_id': shareId,
      'paths': paths,
    });
  }

  Future<PublishResult> republishShare(RepublishShareOptions opts) async {
    final j = await _request('POST', '/local/v1/shares/republish', body: opts.toJson());
    return PublishResult.fromJson(j);
  }

  Future<BatchRepublishResult> batchRepublishShares(BatchRepublishOptions opts) async {
    final j = await _request('POST', '/local/v1/shares/republish-batch', body: opts.toJson());
    return BatchRepublishResult.fromJson(j);
  }

  Future<LinkInspection> inspectLink({
    required String url,
    String passcode = '',
    String domainName = '',
    String domainPassword = '',
  }) async {
    final j = await _request('POST', '/local/v1/links/inspect', body: {
      'url': url,
      'passcode': passcode,
      'domain_name': domainName,
      'domain_password': domainPassword,
    });
    return LinkInspection.fromJson(j);
  }

  Future<List<TransferTask>> listTransfers() async {
    final j = await _request('GET', '/local/v1/transfers');
    return ((j['transfers'] as List?) ?? const [])
        .map((e) => TransferTask.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  Future<({String savePath, String transportMode})> downloadLink({
    required String rawUrl,
    required String outputDir,
    String passcode = '',
    String domainName = '',
    String domainPassword = '',
    int fileIndex = 0,
    bool zipMode = false,
  }) async {
    final j = await _request('POST', '/local/v1/transfers', body: {
      'raw_url': rawUrl,
      'output_dir': outputDir,
      'passcode': passcode,
      'domain_name': domainName,
      'domain_password': domainPassword,
      'file_index': fileIndex,
      'zip_mode': zipMode,
    });
    return (
      savePath: (j['save_path'] ?? '') as String,
      transportMode: (j['transport_mode'] ?? '') as String,
    );
  }

  Future<void> controlTransfer(String taskId, String action) async {
    await _request('PATCH', '/local/v1/transfers', body: {
      'task_id': taskId,
      'action': action,
    });
  }

  Future<void> deleteTransfer(String taskId, {bool deleteFile = false}) async {
    final q = deleteFile ? '&delete_file=true' : '';
    await _request('DELETE', '/local/v1/transfers?task_id=${Uri.encodeQueryComponent(taskId)}$q');
  }

  Future<({bool lanOpen, int lanPort, List<LanPeer> peers})> listLanPeers() async {
    final j = await _request('GET', '/local/v1/lan/peers');
    final peers = ((j['peers'] as List?) ?? const [])
        .whereType<Map<String, dynamic>>()
        .map(LanPeer.fromJson)
        .toList();
    return (
      lanOpen: (j['lan_open'] ?? false) as bool,
      lanPort: ((j['lan_port'] ?? 0) as num).toInt(),
      peers: peers,
    );
  }

  Future<int> toggleLanOpenMode({required bool enable, String pin = ''}) async {
    final j = await _request('POST', '/local/v1/lan/toggle', body: {
      'enable': enable,
      'pin': pin,
    });
    return ((j['port'] ?? 0) as num).toInt();
  }

  Future<void> shutdown() async {
    try {
      await _request('POST', '/local/v1/shutdown').timeout(const Duration(seconds: 2));
    } catch (_) {}
  }

  /// 订阅 /local/v1/events SSE 实时事件流。
  /// 使用 StreamController 而非 async* + await for，避免 SSE 长连接静默期间 cancel() 挂死退出流程。
  Stream<String> subscribeEvents() {
    final controller = StreamController<String>();
    StreamSubscription<String>? upstream;
    var canceled = false;

    controller.onListen = () {
      final req = http.Request('GET', Uri.parse('$_base/local/v1/events'))
        ..headers['Authorization'] = 'Bearer $token'
        ..headers['Accept'] = 'text/event-stream';
      _http.send(req).then((res) {
        if (canceled || controller.isClosed) {
          unawaited(res.stream.listen((_) {}).cancel());
          return;
        }
        if (res.statusCode >= 400) {
          unawaited(res.stream.listen((_) {}).cancel());
          controller.addError(ApiException('ERR_SSE_HTTP_${res.statusCode}', '事件流连接失败 (${res.statusCode})'));
          unawaited(controller.close());
          return;
        }
        upstream = res.stream
            .transform(utf8.decoder)
            .transform(const LineSplitter())
            .listen(
              (line) {
                if (!canceled && !controller.isClosed && line.startsWith('event:')) {
                  controller.add(line.substring(6).trim());
                }
              },
              onError: (Object err, StackTrace st) {
                if (!canceled && !controller.isClosed) {
                  controller.addError(err, st);
                }
              },
              onDone: () {
                if (!controller.isClosed) {
                  unawaited(controller.close());
                }
              },
            );
      }).catchError((Object err, StackTrace st) {
        if (!canceled && !controller.isClosed) {
          controller.addError(err, st);
          unawaited(controller.close());
        }
      });
    };

    controller.onCancel = () async {
      canceled = true;
      final sub = upstream;
      upstream = null;
      if (sub != null) {
        try {
          await sub.cancel();
        } catch (_) {}
      }
    };

    return controller.stream;
  }

  void dispose() {
    _http.close();
  }
}
