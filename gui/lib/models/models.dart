// 客户端核心数据模型（与 internal/localrpc 返回的 snake_case JSON 一一对应）

class ServerCapabilities {
  final String serverVersion;
  final bool relayEnabled;
  final int relayMaxFileBytes;
  final int relayPerConnBps;
  final bool textCacheEnabled;
  final int textCacheMaxBytes;
  final bool domainAllowPublicCreate;

  const ServerCapabilities({
    this.serverVersion = '',
    this.relayEnabled = false,
    this.relayMaxFileBytes = 0,
    this.relayPerConnBps = 0,
    this.textCacheEnabled = true,
    this.textCacheMaxBytes = 1048576,
    this.domainAllowPublicCreate = true,
  });

  factory ServerCapabilities.fromJson(Map<String, dynamic> j) => ServerCapabilities(
        serverVersion: (j['server_version'] ?? '') as String,
        relayEnabled: (j['relay_enabled'] ?? false) as bool,
        relayMaxFileBytes: ((j['relay_max_file_bytes'] ?? 0) as num).toInt(),
        relayPerConnBps: ((j['relay_per_conn_bps'] ?? 0) as num).toInt(),
        textCacheEnabled: (j['text_cache_enabled'] ?? true) as bool,
        textCacheMaxBytes: ((j['text_cache_max_bytes'] ?? 1048576) as num).toInt(),
        domainAllowPublicCreate: (j['domain_allow_public_create'] ?? true) as bool,
      );
}

class ServerStatus {
  final String serverId;
  final String name;
  final String baseUrl;
  final bool connected;
  final ServerCapabilities capabilities;
  final List<String> domains;

  const ServerStatus({
    required this.serverId,
    required this.name,
    required this.baseUrl,
    required this.connected,
    required this.capabilities,
    required this.domains,
  });

  factory ServerStatus.fromJson(Map<String, dynamic> j) => ServerStatus(
        serverId: (j['server_id'] ?? '') as String,
        name: (j['name'] ?? '') as String,
        baseUrl: (j['base_url'] ?? '') as String,
        connected: (j['connected'] ?? false) as bool,
        capabilities: ServerCapabilities.fromJson(
          (j['capabilities'] as Map<String, dynamic>?) ?? const {},
        ),
        domains: ((j['domains'] as List?) ?? const []).cast<String>(),
      );
}

class AppStatus {
  final String nodeId;
  final String publicProfileToken;
  final String nickname;
  final String version;
  final bool lanOpen;
  final List<ServerStatus> servers;

  const AppStatus({
    required this.nodeId,
    required this.publicProfileToken,
    required this.nickname,
    required this.version,
    required this.lanOpen,
    required this.servers,
  });

  factory AppStatus.fromJson(Map<String, dynamic> j) => AppStatus(
        nodeId: (j['node_id'] ?? '') as String,
        publicProfileToken: (j['public_profile_token'] ?? '') as String,
        nickname: (j['nickname'] ?? '') as String,
        version: (j['version'] ?? '') as String,
        lanOpen: (j['lan_open'] ?? false) as bool,
        servers: ((j['servers'] as List?) ?? const [])
            .map((e) => ServerStatus.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
}

class PeerInfo {
  final String nodeId;
  final String nickname;
  final String platform;

  const PeerInfo({
    required this.nodeId,
    required this.nickname,
    required this.platform,
  });

  factory PeerInfo.fromJson(Map<String, dynamic> j) => PeerInfo(
        nodeId: (j['node_id'] ?? '') as String,
        nickname: (j['nickname'] ?? '') as String,
        platform: (j['platform'] ?? '') as String,
      );
}

class DomainShareView {
  final String shareId;
  final String shareToken;
  final String shareBaseUrl;
  final String nodeId;
  final String nickname;
  final bool publisherOnline;
  final String kind;
  final String title;
  final int totalSize;
  final int fileCount;
  final bool e2eeEnabled;
  final bool hasPasscode;
  final bool requireDomainAuth;
  final bool textCached;
  final int? expiresAt;

  const DomainShareView({
    required this.shareId,
    required this.shareToken,
    required this.shareBaseUrl,
    required this.nodeId,
    required this.nickname,
    required this.publisherOnline,
    required this.kind,
    required this.title,
    required this.totalSize,
    required this.fileCount,
    required this.e2eeEnabled,
    required this.hasPasscode,
    required this.requireDomainAuth,
    required this.textCached,
    this.expiresAt,
  });

  factory DomainShareView.fromJson(Map<String, dynamic> j) => DomainShareView(
        shareId: (j['share_id'] ?? '') as String,
        shareToken: (j['share_token'] ?? '') as String,
        shareBaseUrl: (j['share_base_url'] ?? '') as String,
        nodeId: (j['node_id'] ?? '') as String,
        nickname: (j['nickname'] ?? '') as String,
        publisherOnline: (j['publisher_online'] ?? false) as bool,
        kind: (j['kind'] ?? 'file') as String,
        title: (j['title'] ?? '') as String,
        totalSize: ((j['total_size'] ?? 0) as num).toInt(),
        fileCount: ((j['file_count'] ?? 0) as num).toInt(),
        e2eeEnabled: (j['e2ee_enabled'] ?? false) as bool,
        hasPasscode: (j['has_passcode'] ?? false) as bool,
        requireDomainAuth: (j['require_domain_auth'] ?? false) as bool,
        textCached: (j['text_cached'] ?? false) as bool,
        expiresAt: (j['expires_at'] as num?)?.toInt(),
      );
}

class DomainView {
  final String serverId;
  final String serverName;
  final String domainName;
  final bool hasPassword;
  final List<PeerInfo> peers;
  final List<DomainShareView> shares;

  const DomainView({
    required this.serverId,
    required this.serverName,
    required this.domainName,
    required this.hasPassword,
    required this.peers,
    required this.shares,
  });

  factory DomainView.fromJson(Map<String, dynamic> j) => DomainView(
        serverId: (j['server_id'] ?? '') as String,
        serverName: (j['server_name'] ?? '') as String,
        domainName: (j['domain_name'] ?? '') as String,
        hasPassword: (j['has_password'] ?? false) as bool,
        peers: ((j['peers'] as List?) ?? const [])
            .map((e) => PeerInfo.fromJson(e as Map<String, dynamic>))
            .toList(),
        shares: ((j['shares'] as List?) ?? const [])
            .map((e) => DomainShareView.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
}

class ShareTarget {
  final String shareId;
  final String serverId;
  final String domainName;
  final String shareToken;
  final String shareBaseUrl;
  final String shareUrl;
  final String syncState;
  final String lastError;

  const ShareTarget({
    required this.shareId,
    required this.serverId,
    required this.domainName,
    required this.shareToken,
    required this.shareBaseUrl,
    required this.shareUrl,
    required this.syncState,
    required this.lastError,
  });

  factory ShareTarget.fromJson(Map<String, dynamic> j) => ShareTarget(
        shareId: (j['share_id'] ?? '') as String,
        serverId: (j['server_id'] ?? '') as String,
        domainName: (j['domain_name'] ?? '') as String,
        shareToken: (j['share_token'] ?? '') as String,
        shareBaseUrl: (j['share_base_url'] ?? '') as String,
        shareUrl: (j['share_url'] ?? '') as String,
        syncState: (j['sync_state'] ?? '') as String,
        lastError: (j['last_error'] ?? '') as String,
      );
}

class LocalShare {
  final String shareId;
  final String kind;
  final String title;
  final int totalSize;
  final int fileCount;
  final String visibilityMode;
  final bool publicProfileVisible;
  final bool e2eeEnabled;
  final bool hasPasscode;
  final bool requireDomainAuth;
  final int? maxDownloads;
  final String ttlPreset;
  final String status;
  final int createdAt;
  final int? expiresAt;
  final List<ShareTarget> targets;

  const LocalShare({
    required this.shareId,
    required this.kind,
    required this.title,
    required this.totalSize,
    required this.fileCount,
    required this.visibilityMode,
    required this.publicProfileVisible,
    required this.e2eeEnabled,
    required this.hasPasscode,
    required this.requireDomainAuth,
    this.maxDownloads,
    required this.ttlPreset,
    required this.status,
    required this.createdAt,
    this.expiresAt,
    this.targets = const [],
  });

  bool get isUnpublished => targets.isEmpty;

  bool isOnlyOnServer(String serverId) =>
      targets.isNotEmpty && targets.every((t) => t.serverId == serverId);

  factory LocalShare.fromJson(Map<String, dynamic> j) => LocalShare(
        shareId: (j['share_id'] ?? '') as String,
        kind: (j['kind'] ?? 'file') as String,
        title: (j['title'] ?? '') as String,
        totalSize: ((j['total_size'] ?? 0) as num).toInt(),
        fileCount: ((j['file_count'] ?? 0) as num).toInt(),
        visibilityMode: (j['visibility_mode'] ?? 'all_domains') as String,
        publicProfileVisible: (j['public_profile_visible'] ?? false) as bool,
        e2eeEnabled: (j['e2ee_enabled'] ?? false) as bool,
        hasPasscode: (j['has_passcode'] ?? false) as bool,
        requireDomainAuth: (j['require_domain_auth'] ?? false) as bool,
        maxDownloads: (j['max_downloads'] as num?)?.toInt(),
        ttlPreset: (j['ttl_preset'] ?? '7d') as String,
        status: (j['status'] ?? 'active') as String,
        createdAt: ((j['created_at'] ?? 0) as num).toInt(),
        expiresAt: (j['expires_at'] as num?)?.toInt(),
        targets: ((j['targets'] as List?) ?? const [])
            .map((e) => ShareTarget.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
}

class TransferTask {
  final String taskId;
  final String direction;
  final String shareId;
  final String shareUrl;
  final String title;
  final String savePath;
  final int totalBytes;
  final int transferredBytes;
  final int speedBps;
  final String transportMode;
  final String status;
  final bool hasPartFile;
  final String errorCode;
  final String errorMessage;
  final int updatedAt;

  const TransferTask({
    required this.taskId,
    required this.direction,
    required this.shareId,
    required this.shareUrl,
    required this.title,
    required this.savePath,
    required this.totalBytes,
    required this.transferredBytes,
    this.speedBps = 0,
    required this.transportMode,
    required this.status,
    this.hasPartFile = false,
    required this.errorCode,
    required this.errorMessage,
    required this.updatedAt,
  });

  factory TransferTask.fromJson(Map<String, dynamic> j) => TransferTask(
        taskId: (j['task_id'] ?? '') as String,
        direction: (j['direction'] ?? 'download') as String,
        shareId: (j['share_id'] ?? '') as String,
        shareUrl: (j['share_url'] ?? '') as String,
        title: (j['title'] ?? '') as String,
        savePath: (j['save_path'] ?? '') as String,
        totalBytes: ((j['total_bytes'] ?? 0) as num).toInt(),
        transferredBytes: ((j['transferred_bytes'] ?? 0) as num).toInt(),
        speedBps: ((j['speed_bps'] ?? 0) as num).toInt(),
        transportMode: (j['transport_mode'] ?? '') as String,
        status: (j['status'] ?? '') as String,
        hasPartFile: (j['has_part_file'] ?? false) as bool,
        errorCode: (j['error_code'] ?? '') as String,
        errorMessage: (j['error_message'] ?? '') as String,
        updatedAt: ((j['updated_at'] ?? 0) as num).toInt(),
      );
}

class ManifestEntry {
  final int index;
  final String path;
  final int size;
  final String mime;

  const ManifestEntry({
    required this.index,
    required this.path,
    required this.size,
    this.mime = '',
  });

  factory ManifestEntry.fromJson(Map<String, dynamic> j) => ManifestEntry(
        index: ((j['index'] ?? 0) as num).toInt(),
        path: (j['path'] ?? '') as String,
        size: ((j['size'] ?? 0) as num).toInt(),
        mime: (j['mime'] ?? '') as String,
      );
}

class LanPeer {
  final String mode;
  final String host;
  final int port;
  final String nickname;
  final bool matchedDomain;

  const LanPeer({
    required this.mode,
    required this.host,
    required this.port,
    this.nickname = '',
    this.matchedDomain = false,
  });

  factory LanPeer.fromJson(Map<String, dynamic> j) => LanPeer(
        mode: (j['mode'] ?? '') as String,
        host: (j['host'] ?? '') as String,
        port: ((j['port'] ?? 0) as num).toInt(),
        nickname: (j['nickname'] ?? '') as String,
        matchedDomain: (j['matched_domain'] ?? false) as bool,
      );
}

class UpdateShareOptions {
  final String shareId;
  final String title;
  final String visibilityMode;
  final List<String> domains;
  final List<String>? serverIds;
  final String? passcode;
  final bool requireDomainAuth;
  final String authDomainName;
  final int? maxDownloads;
  final bool publicProfileVisible;

  const UpdateShareOptions({
    required this.shareId,
    required this.title,
    required this.visibilityMode,
    this.domains = const [],
    this.serverIds,
    this.passcode,
    this.requireDomainAuth = false,
    this.authDomainName = '',
    this.maxDownloads,
    this.publicProfileVisible = false,
  });

  Map<String, dynamic> toJson() {
    final m = <String, dynamic>{
      'share_id': shareId,
      'title': title,
      'visibility_mode': visibilityMode,
      'domains': domains,
      'require_domain_auth': requireDomainAuth,
      'auth_domain_name': authDomainName,
      'max_downloads': maxDownloads,
      'public_profile_visible': publicProfileVisible,
    };
    if (serverIds != null) {
      m['server_ids'] = serverIds;
    }
    if (passcode != null) {
      m['passcode'] = passcode;
    }
    return m;
  }
}

class RepublishShareOptions {
  final String shareId;
  final String visibilityMode;
  final List<String> domains;
  final List<String> serverIds;
  final String ttlPreset;

  const RepublishShareOptions({
    required this.shareId,
    this.visibilityMode = '',
    this.domains = const [],
    this.serverIds = const [],
    this.ttlPreset = '',
  });

  Map<String, dynamic> toJson() => {
        'share_id': shareId,
        'visibility_mode': visibilityMode,
        'domains': domains,
        'server_ids': serverIds,
        'ttl_preset': ttlPreset,
      };
}

class BatchRepublishOptions {
  final List<String> shareIds;
  final String visibilityMode;
  final List<String> domains;
  final List<String> serverIds;
  final String ttlPreset;

  const BatchRepublishOptions({
    required this.shareIds,
    this.visibilityMode = '',
    this.domains = const [],
    this.serverIds = const [],
    this.ttlPreset = '',
  });

  Map<String, dynamic> toJson() => {
        'share_ids': shareIds,
        'visibility_mode': visibilityMode,
        'domains': domains,
        'server_ids': serverIds,
        'ttl_preset': ttlPreset,
      };
}

class BatchRepublishItemResult {
  final String shareId;
  final String title;
  final bool ok;
  final List<ShareURL> urls;
  final List<String> warnings;
  final String error;

  const BatchRepublishItemResult({
    required this.shareId,
    required this.title,
    required this.ok,
    this.urls = const [],
    this.warnings = const [],
    this.error = '',
  });

  factory BatchRepublishItemResult.fromJson(Map<String, dynamic> j) => BatchRepublishItemResult(
        shareId: (j['share_id'] ?? '') as String,
        title: (j['title'] ?? '') as String,
        ok: (j['ok'] ?? false) as bool,
        urls: ((j['urls'] as List?) ?? const [])
            .map((e) => ShareURL.fromJson(e as Map<String, dynamic>))
            .toList(),
        warnings: ((j['warnings'] as List?) ?? const []).cast<String>(),
        error: (j['error'] ?? '') as String,
      );
}

class BatchRepublishResult {
  final int succeeded;
  final int failed;
  final List<BatchRepublishItemResult> results;

  const BatchRepublishResult({
    required this.succeeded,
    required this.failed,
    required this.results,
  });

  factory BatchRepublishResult.fromJson(Map<String, dynamic> j) => BatchRepublishResult(
        succeeded: ((j['succeeded'] ?? 0) as num).toInt(),
        failed: ((j['failed'] ?? 0) as num).toInt(),
        results: ((j['results'] as List?) ?? const [])
            .map((e) => BatchRepublishItemResult.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
}

class ShareURL {
  final String serverId;
  final String serverName;
  final String shareToken;
  final String shareBaseUrl;
  final String shareUrl;

  const ShareURL({
    required this.serverId,
    required this.serverName,
    required this.shareToken,
    required this.shareBaseUrl,
    required this.shareUrl,
  });

  factory ShareURL.fromJson(Map<String, dynamic> j) => ShareURL(
        serverId: (j['server_id'] ?? '') as String,
        serverName: (j['server_name'] ?? '') as String,
        shareToken: (j['share_token'] ?? '') as String,
        shareBaseUrl: (j['share_base_url'] ?? '') as String,
        shareUrl: (j['share_url'] ?? '') as String,
      );
}

class PublishResult {
  final String shareId;
  final String title;
  final String kind;
  final int totalSize;
  final bool textCached;
  final List<ShareURL> urls;
  final List<String> warnings;

  const PublishResult({
    required this.shareId,
    required this.title,
    required this.kind,
    required this.totalSize,
    required this.textCached,
    required this.urls,
    required this.warnings,
  });

  factory PublishResult.fromJson(Map<String, dynamic> j) => PublishResult(
        shareId: (j['share_id'] ?? '') as String,
        title: (j['title'] ?? '') as String,
        kind: (j['kind'] ?? 'file') as String,
        totalSize: ((j['total_size'] ?? 0) as num).toInt(),
        textCached: (j['text_cached'] ?? false) as bool,
        urls: ((j['urls'] as List?) ?? const [])
            .map((e) => ShareURL.fromJson(e as Map<String, dynamic>))
            .toList(),
        warnings: ((j['warnings'] as List?) ?? const []).cast<String>(),
      );
}

class LinkInspection {
  final String rawUrl;
  final String serverBaseUrl;
  final String shareToken;
  final bool hasHashKey;
  final String decryptedName;
  final String estimatedPath;
  final Map<String, dynamic> meta;
  final List<ManifestEntry> entries;
  final String cachedTextPreview;

  const LinkInspection({
    required this.rawUrl,
    required this.serverBaseUrl,
    required this.shareToken,
    required this.hasHashKey,
    required this.decryptedName,
    required this.estimatedPath,
    required this.meta,
    this.entries = const [],
    this.cachedTextPreview = '',
  });

  factory LinkInspection.fromJson(Map<String, dynamic> j) {
    final meta = (j['meta'] as Map<String, dynamic>?) ?? const {};
    final dm = j['decrypted_manifest'] as Map<String, dynamic>?;
    final rawManifest = dm ?? (meta['manifest'] as Map<String, dynamic>?);
    final rawEntries = (rawManifest?['entries'] as List?) ?? const [];
    return LinkInspection(
      rawUrl: (j['raw_url'] ?? '') as String,
      serverBaseUrl: (j['server_base_url'] ?? '') as String,
      shareToken: (j['share_token'] ?? '') as String,
      hasHashKey: (j['has_hash_key'] ?? false) as bool,
      decryptedName: (j['decrypted_name'] ?? '') as String,
      estimatedPath: (j['estimated_path'] ?? 'unavailable') as String,
      meta: meta,
      entries: rawEntries
          .whereType<Map<String, dynamic>>()
          .map(ManifestEntry.fromJson)
          .toList(),
      cachedTextPreview: (j['cached_text_preview'] ?? '') as String,
    );
  }

  bool get unlocked => (meta['unlocked'] ?? false) as bool;
  bool get passcodeRequired => (meta['passcode_required'] ?? false) as bool;
  bool get domainAuthRequired => (meta['domain_auth_required'] ?? false) as bool;
  bool get domainKeyUnlockAvailable => (meta['domain_key_unlock_available'] ?? false) as bool;
  bool get e2eeEnabled => (meta['e2ee_enabled'] ?? false) as bool;
  bool get relayEnabled => (meta['relay_enabled'] ?? false) as bool;
  bool get publisherOnline => (meta['publisher_online'] ?? false) as bool;
  bool get textCached => (meta['text_cached'] ?? false) as bool;
  String get kind => (meta['kind'] ?? 'file') as String;
  int get totalSize => ((meta['total_size'] ?? 0) as num).toInt();
  int get fileCount => ((meta['file_count'] ?? 0) as num).toInt();
  String get publisherNickname => (meta['publisher_nickname'] ?? '') as String;
}

class PublishOptions {
  final String kind;
  final List<String> paths;
  final String text;
  final String title;
  final String ttlPreset;
  final String visibilityMode;
  final List<String> domains;
  final List<String> serverIds;
  final bool e2ee;
  final String passcode;
  final bool requireDomainAuth;
  final String authDomainName;
  final int? maxDownloads;
  final bool publicProfileVisible;

  const PublishOptions({
    required this.kind,
    this.paths = const [],
    this.text = '',
    this.title = '',
    this.ttlPreset = '7d',
    this.visibilityMode = 'all_domains',
    this.domains = const [],
    this.serverIds = const [],
    this.e2ee = false,
    this.passcode = '',
    this.requireDomainAuth = false,
    this.authDomainName = '',
    this.maxDownloads,
    this.publicProfileVisible = false,
  });

  Map<String, dynamic> toJson() => {
        'kind': kind,
        'paths': paths,
        'text': text,
        'title': title,
        'ttl_preset': ttlPreset,
        'visibility_mode': visibilityMode,
        'domains': domains,
        'server_ids': serverIds,
        'e2ee': e2ee,
        'passcode': passcode,
        'require_domain_auth': requireDomainAuth,
        'auth_domain_name': authDomainName,
        'max_downloads': maxDownloads,
        'public_profile_visible': publicProfileVisible,
      };
}

String formatBytes(int bytes) {
  if (bytes <= 0) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB'];
  var i = 0;
  var v = bytes.toDouble();
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return '${v.toStringAsFixed(i == 0 ? 0 : 2)} ${units[i]}';
}

String transportLabel(String mode) {
  switch (mode) {
    case 'lan':
      return '局域网直连';
    case 'direct_tcp':
      return '公网直连 TCP';
    case 'quic':
      return 'QUIC P2P';
    case 'webrtc':
      return 'WebRTC P2P';
    case 'relay':
      return '服务端中转';
    case 'text_cache':
      return '文本暂存';
    default:
      return '不可用';
  }
}

String visibilityLabel(String mode) {
  switch (mode) {
    case 'all_domains':
      return '全部域';
    case 'selected_domains':
      return '指定域';
    case 'link_only':
      return '仅链接可见';
    default:
      return mode;
  }
}
