import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:multi_share_gui/models/models.dart';
import 'package:multi_share_gui/services/local_api_client.dart';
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
}
