import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:multi_share_gui/models/models.dart';
import 'package:multi_share_gui/screens/transfers_screen.dart';
import 'package:multi_share_gui/services/core_bridge.dart';
import 'package:multi_share_gui/services/local_api_client.dart';
import 'package:multi_share_gui/services/platform_service.dart';
import 'package:multi_share_gui/state/app_state.dart';
import 'package:multi_share_gui/widgets/link_preview_dialog.dart';
import 'package:multi_share_gui/widgets/publish_dialog.dart';

void main() {
  const server = ServerStatus(
    serverId: 's1',
    name: '主服',
    baseUrl: 'https://share.example.com',
    connected: true,
    capabilities: ServerCapabilities(relayEnabled: false),
    domains: ['open-room'],
  );

  const openDomain = DomainView(
    serverId: 's1',
    serverName: '主服',
    domainName: 'open-room',
    hasPassword: false,
    peers: [],
    shares: [],
  );

  const secretDomain = DomainView(
    serverId: 's1',
    serverName: '主服',
    domainName: 'secret-room',
    hasPassword: true,
    peers: [],
    shares: [],
  );

  testWidgets('发布弹窗按顶部模式只展示对应的选择按钮', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: PublishDialog(
            servers: const [server],
            domains: const [openDomain],
            onPublish: (_) async => const PublishResult(
              shareId: 'id',
              title: 't',
              kind: 'file',
              totalSize: 1,
              textCached: false,
              urls: [],
              warnings: [],
            ),
          ),
        ),
      ),
    );

    expect(find.text('选择文件'), findsOneWidget);
    expect(find.text('选择文件夹'), findsNothing);
    expect(find.textContaining('尚未选择文件'), findsOneWidget);

    await tester.tap(find.text('文件夹'));
    await tester.pumpAndSettle();
    expect(find.text('选择文件'), findsNothing);
    expect(find.text('选择文件夹'), findsOneWidget);
    expect(find.textContaining('尚未选择文件夹'), findsOneWidget);

    await tester.tap(find.text('纯文本'));
    await tester.pumpAndSettle();
    expect(find.text('选择文件'), findsNothing);
    expect(find.text('选择文件夹'), findsNothing);
  });

  testWidgets('无密码域禁止域内 E2EE，切换为仅链接可见后允许开启', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: PublishDialog(
            servers: const [server],
            domains: const [openDomain],
            onPublish: (_) async => const PublishResult(
              shareId: 'id',
              title: 't',
              kind: 'text',
              totalSize: 1,
              textCached: true,
              urls: [],
              warnings: [],
            ),
          ),
        ),
      ),
    );

    expect(find.textContaining('无密码域不支持域内 E2EE'), findsOneWidget);
    final e2eeTile = tester.widget<SwitchListTile>(find.byKey(const Key('switch_e2ee')));
    expect(e2eeTile.onChanged, isNull);

    // 切换可见范围为「仅链接可见（单独分享）」
    await tester.tap(find.text('全部已加入域'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('仅链接可见（单独分享）').last);
    await tester.pumpAndSettle();

    final e2eeAfter = tester.widget<SwitchListTile>(find.byKey(const Key('switch_e2ee')));
    expect(e2eeAfter.onChanged, isNotNull);

    // 仅链接可见时个人主页开关必须禁用
    final pubTile = tester.widget<SwitchListTile>(find.byKey(const Key('switch_public_profile')));
    expect(pubTile.onChanged, isNull);
  });

  testWidgets('包含有密码域时禁用个人主页公开开关', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: PublishDialog(
            servers: const [server],
            domains: const [secretDomain],
            onPublish: (_) async => const PublishResult(
              shareId: 'id',
              title: 't',
              kind: 'text',
              totalSize: 1,
              textCached: true,
              urls: [],
              warnings: [],
            ),
          ),
        ),
      ),
    );

    final pubTile = tester.widget<SwitchListTile>(find.byKey(const Key('switch_public_profile')));
    expect(pubTile.onChanged, isNull);
  });

  testWidgets('LinkPreviewDialog 支持深链预览并展示 ERR_P2P_FAILED_RELAY_DISABLED 标准文案', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: LinkPreviewDialog(
            initialUrl: 'multishare://open?url=https%3A%2F%2Fshare.example.com%2Fs%2Fabc',
            defaultOutputDir: '/tmp',
            onInspect: ({
              required String url,
              String passcode = '',
              String domainName = '',
              String domainPassword = '',
            }) async =>
                const LinkInspection(
              rawUrl: 'https://share.example.com/s/abc',
              serverBaseUrl: 'https://share.example.com',
              shareToken: 'abc',
              hasHashKey: false,
              decryptedName: '演示文件.zip',
              estimatedPath: 'webrtc',
              meta: {
                'unlocked': true,
                'kind': 'file',
                'total_size': 1024,
                'file_count': 1,
                'publisher_online': true,
                'relay_enabled': false,
                'publisher_nickname': '测试机',
              },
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
              throw const ApiException(
                'ERR_P2P_FAILED_RELAY_DISABLED',
                '无法建立 P2P 直连，且当前服务端未开启转发选项',
              );
            },
          ),
        ),
      ),
    );

    await tester.pumpAndSettle();
    expect(find.text('演示文件.zip'), findsOneWidget);

    await tester.tap(find.byKey(const Key('btn_confirm_download')));
    await tester.pumpAndSettle();

    expect(find.textContaining('无法建立 P2P 直连，且当前服务端未开启转发选项'), findsOneWidget);
  });

  testWidgets('LinkPreviewDialog 展示目录树单文件点选与暂存文本预览', (tester) async {
    int? downloadedIdx;
    bool? downloadedZip;
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: LinkPreviewDialog(
            initialUrl: 'https://share.example.com/s/dir1',
            defaultOutputDir: '/tmp',
            onInspect: ({
              required String url,
              String passcode = '',
              String domainName = '',
              String domainPassword = '',
            }) async =>
                const LinkInspection(
              rawUrl: 'https://share.example.com/s/dir1',
              serverBaseUrl: 'https://share.example.com',
              shareToken: 'dir1',
              hasHashKey: false,
              decryptedName: '项目资料',
              estimatedPath: 'lan',
              meta: {
                'unlocked': true,
                'kind': 'folder',
                'total_size': 3072,
                'file_count': 2,
                'publisher_online': true,
                'relay_enabled': false,
                'publisher_nickname': '主机A',
              },
              entries: [
                ManifestEntry(index: 0, path: 'docs/readme.md', size: 1024),
                ManifestEntry(index: 1, path: 'docs/spec.pdf', size: 2048),
              ],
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
              downloadedIdx = fileIndex;
              downloadedZip = zipMode;
              return (savePath: '/tmp/spec.pdf', transportMode: 'lan');
            },
          ),
        ),
      ),
    );

    await tester.pumpAndSettle();
    expect(find.textContaining('spec.pdf'), findsOneWidget);

    // 点选第二个文件，应切换为单文件下载模式并传出 fileIndex=1
    await tester.tap(find.textContaining('spec.pdf'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('btn_confirm_download')));
    await tester.pumpAndSettle();

    expect(downloadedIdx, 1);
    expect(downloadedZip, isFalse);
    expect(find.textContaining('下载完成（链路：局域网直连）'), findsOneWidget);
  });

  testWidgets('LinkPreviewDialog 展示暂存纯文本在线预览与复制按钮', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: LinkPreviewDialog(
            initialUrl: 'https://share.example.com/s/txt1',
            defaultOutputDir: '/tmp',
            onInspect: ({
              required String url,
              String passcode = '',
              String domainName = '',
              String domainPassword = '',
            }) async =>
                const LinkInspection(
              rawUrl: 'https://share.example.com/s/txt1',
              serverBaseUrl: 'https://share.example.com',
              shareToken: 'txt1',
              hasHashKey: true,
              decryptedName: '剪贴板片段',
              estimatedPath: 'text_cache',
              meta: {
                'unlocked': true,
                'kind': 'text',
                'total_size': 32,
                'file_count': 1,
                'publisher_online': false,
                'text_cached': true,
              },
              cachedTextPreview: 'hello cached text preview',
            ),
            onDownload: ({
              required String rawUrl,
              required String outputDir,
              String passcode = '',
              String domainName = '',
              String domainPassword = '',
              int fileIndex = 0,
              bool zipMode = false,
            }) async =>
                (savePath: '/tmp/text.txt', transportMode: 'text_cache'),
          ),
        ),
      ),
    );

    await tester.pumpAndSettle();
    expect(find.text('hello cached text preview'), findsOneWidget);
    expect(find.text('复制文本'), findsOneWidget);
  });

  testWidgets('TransfersScreen 展示实时速率与暂停/续传控制按钮', (tester) async {
    final state = AppState(bridge: CoreBridge(), platform: PlatformService());
    state.transfers = const [
      TransferTask(
        taskId: 't1',
        direction: 'download',
        shareId: 's1',
        shareUrl: 'https://share.example.com/s/a',
        title: 'running.bin',
        savePath: '/tmp/running.bin',
        totalBytes: 10240,
        transferredBytes: 5120,
        speedBps: 2048,
        transportMode: 'lan',
        status: 'running',
        errorCode: '',
        errorMessage: '',
        updatedAt: 1,
      ),
      TransferTask(
        taskId: 't2',
        direction: 'download',
        shareId: 's2',
        shareUrl: 'https://share.example.com/s/b',
        title: 'paused.bin',
        savePath: '/tmp/paused.bin',
        totalBytes: 10240,
        transferredBytes: 4096,
        speedBps: 0,
        transportMode: 'webrtc',
        status: 'paused',
        errorCode: '',
        errorMessage: '',
        updatedAt: 2,
      ),
    ];

    await tester.pumpWidget(MaterialApp(home: Scaffold(body: TransfersScreen(state: state))));
    await tester.pumpAndSettle();

    expect(find.textContaining('2.00 KiB/s'), findsOneWidget);
    expect(find.byIcon(Icons.pause), findsOneWidget);
    expect(find.byIcon(Icons.play_arrow), findsOneWidget);
    expect(find.byIcon(Icons.stop), findsNWidgets(2));
  });
}
