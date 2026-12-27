import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:multi_share_gui/models/models.dart';
import 'package:multi_share_gui/screens/domains_screen.dart';
import 'package:multi_share_gui/screens/lan_screen.dart';
import 'package:multi_share_gui/screens/my_shares_screen.dart';
import 'package:multi_share_gui/screens/settings_screen.dart';
import 'package:multi_share_gui/services/core_bridge.dart';
import 'package:multi_share_gui/services/platform_service.dart';
import 'package:multi_share_gui/state/app_state.dart';
import 'package:multi_share_gui/theme/app_theme.dart';

void main() {
  AppState buildPopulatedState() {
    final state = AppState(bridge: CoreBridge(), platform: PlatformService());
    state.defaultDownloadDir = '/tmp/downloads';
    state.status = const AppStatus(
      nodeId: 'node_1234567890abcdef',
      nickname: '开发工作站',
      publicProfileToken: 'pub_tok_demo',
      lanOpen: false,
      version: '1.0.0-rc1',
      servers: [
        ServerStatus(
          serverId: 's1',
          name: '主节点',
          baseUrl: 'https://share.example.com',
          connected: true,
          capabilities: ServerCapabilities(relayEnabled: true, textCacheEnabled: true),
          domains: ['dev-team'],
        ),
      ],
    );
    state.domains = const [
      DomainView(
        serverId: 's1',
        serverName: '主节点',
        domainName: 'dev-team',
        hasPassword: true,
        peers: [
          PeerInfo(nodeId: 'n1', nickname: '笔记本', platform: 'windows'),
          PeerInfo(nodeId: 'n2', nickname: '测试手机', platform: 'android'),
        ],
        shares: [
          DomainShareView(
            shareId: 'sh1',
            shareToken: 'tok1',
            shareBaseUrl: 'https://share.example.com/s/tok1',
            nodeId: 'n1',
            nickname: '笔记本',
            kind: 'file',
            title: 'release-v1.0.zip',
            totalSize: 10485760,
            fileCount: 1,
            e2eeEnabled: true,
            textCached: false,
            hasPasscode: false,
            requireDomainAuth: false,
            publisherOnline: true,
          ),
        ],
      ),
    ];
    state.shares = const [
      LocalShare(
        shareId: 'sh1',
        kind: 'folder',
        title: '项目文档包',
        totalSize: 2048000,
        fileCount: 12,
        visibilityMode: 'all_domains',
        e2eeEnabled: true,
        hasPasscode: true,
        requireDomainAuth: false,
        publicProfileVisible: false,
        ttlPreset: '7d',
        status: 'active',
        createdAt: 1700000000000,
        targets: [
          ShareTarget(
            shareId: 'sh1',
            serverId: 's1',
            domainName: 'dev-team',
            shareToken: 'tok1',
            shareBaseUrl: 'https://share.example.com/s/tok1',
            shareUrl: 'https://share.example.com/s/tok1#k=abc',
            syncState: 'synced',
            lastError: '',
          ),
        ],
      ),
    ];
    state.lanPeers = const [
      LanPeer(mode: 'domain_accel', host: '192.168.1.25', port: 44321, nickname: '书房主机', matchedDomain: true),
    ];
    return state;
  }

  for (final themePair in [('暗色主题', AppTheme.dark()), ('浅色主题', AppTheme.light())]) {
    for (final viewport in [('桌面宽屏', const Size(1280, 800)), ('移动窄屏', const Size(390, 844))]) {
      testWidgets('全页面在${themePair.$1}与${viewport.$1}下渲染无异常与溢出', (tester) async {
        tester.view.physicalSize = viewport.$2;
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.resetPhysicalSize);
        addTearDown(tester.view.resetDevicePixelRatio);

        final state = buildPopulatedState();

        await tester.pumpWidget(
          MaterialApp(
            theme: themePair.$2,
            home: Scaffold(body: DomainsScreen(state: state, onOpenShareUrl: (_) {})),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('域与发现'), findsOneWidget);
        expect(find.text('release-v1.0.zip'), findsOneWidget);

        await tester.pumpWidget(
          MaterialApp(
            theme: themePair.$2,
            home: Scaffold(body: MySharesScreen(state: state)),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('我的分享'), findsOneWidget);
        expect(find.text('项目文档包'), findsOneWidget);

        await tester.pumpWidget(
          MaterialApp(
            theme: themePair.$2,
            home: Scaffold(body: LanScreen(state: state)),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('局域网直连'), findsOneWidget);
        expect(find.text('书房主机'), findsOneWidget);

        await tester.pumpWidget(
          MaterialApp(
            theme: themePair.$2,
            home: Scaffold(body: SettingsScreen(state: state)),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('设置'), findsOneWidget);
        expect(find.text('界面外观主题'), findsOneWidget);
      });
    }
  }
}
