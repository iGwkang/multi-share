import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:multi_share_gui/models/models.dart';
import 'package:multi_share_gui/screens/domains_screen.dart';
import 'package:multi_share_gui/screens/lan_screen.dart';
import 'package:multi_share_gui/screens/my_shares_screen.dart';
import 'package:multi_share_gui/screens/settings_screen.dart';
import 'package:multi_share_gui/services/core_bridge.dart';
import 'package:multi_share_gui/services/local_api_client.dart';
import 'package:multi_share_gui/services/platform_service.dart';
import 'package:multi_share_gui/state/app_state.dart';
import 'package:multi_share_gui/theme/app_theme.dart';
import 'package:multi_share_gui/widgets/publish_dialog.dart';

class _FakeDomainsApiClient implements LocalApiClient {
  List<ServerStatus> servers;
  List<DomainView> domains;
  final List<String> removedServerIds = [];
  bool? lastDeleteOrphanShares;

  _FakeDomainsApiClient({
    required this.servers,
    required this.domains,
  });

  @override
  Future<void> removeServer(String idOrName, {bool deleteOrphanShares = false}) async {
    removedServerIds.add(idOrName);
    lastDeleteOrphanShares = deleteOrphanShares;
    servers = servers.where((s) => s.serverId != idOrName && s.name != idOrName).toList();
    domains = domains.where((d) => d.serverId != idOrName).toList();
  }

  @override
  Future<AppStatus> getStatus() async => AppStatus(
        nodeId: 'node_1234567890abcdef',
        nickname: '测试终端',
        publicProfileToken: 'pub_tok_demo',
        lanOpen: false,
        version: '1.0.0-rc1',
        servers: servers,
      );

  @override
  Future<List<DomainView>> listDomains() async => domains;

  @override
  Future<List<LocalShare>> listShares({String status = 'all'}) async => const [];

  @override
  Future<List<TransferTask>> listTransfers() async => const [];

  @override
  void dispose() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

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

  testWidgets('加入域弹窗在超长服务端地址下不发生横向溢出且省略显示', (tester) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    final state = AppState(bridge: CoreBridge(), platform: PlatformService());
    state.status = const AppStatus(
      nodeId: 'node_1234567890abcdef',
      nickname: '测试终端',
      publicProfileToken: 'pub_tok_demo',
      lanOpen: false,
      version: '1.0.0-rc1',
      servers: [
        ServerStatus(
          serverId: 's_long_1',
          name: 'mshare.gwkang.dpdns.org:8443',
          baseUrl: 'https://mshare.gwkang.dpdns.org:8443',
          connected: true,
          capabilities: ServerCapabilities(relayEnabled: true, textCacheEnabled: true),
          domains: [],
        ),
        ServerStatus(
          serverId: 's_long_2',
          name: '超长自定义别名节点-公司测试环境',
          baseUrl: 'https://very-long-subdomain.mshare.gwkang.dpdns.org:8443/custom/path',
          connected: true,
          capabilities: ServerCapabilities(relayEnabled: false, textCacheEnabled: false),
          domains: [],
        ),
      ],
    );

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(body: DomainsScreen(state: state, onOpenShareUrl: (_) {})),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('加入域').first);
    await tester.pumpAndSettle();

    expect(
      find.descendant(of: find.byType(AlertDialog), matching: find.text('加入或创建域')),
      findsOneWidget,
    );
    // 别名与 URL authority 相同时避免重复拼接域名
    final firstLabel = find.text('https://mshare.gwkang.dpdns.org:8443');
    expect(firstLabel, findsOneWidget);

    final dialogRect = tester.getRect(find.byType(AlertDialog));
    final dropdownRect = tester.getRect(find.byType(DropdownButtonFormField<String>));
    final labelRect = tester.getRect(firstLabel);
    expect(dropdownRect.right, lessThanOrEqualTo(dialogRect.right));
    expect(labelRect.right, lessThanOrEqualTo(dropdownRect.right));

    // 切换到超长自定义别名 + 超长 URL 选项，同样不应溢出
    await tester.tap(find.byType(DropdownButtonFormField<String>));
    await tester.pumpAndSettle();
    const secondText =
        '超长自定义别名节点-公司测试环境 (https://very-long-subdomain.mshare.gwkang.dpdns.org:8443/custom/path)';
    await tester.tap(find.text(secondText).last);
    await tester.pumpAndSettle();

    final secondRect = tester.getRect(find.text(secondText));
    expect(secondRect.right, lessThanOrEqualTo(dropdownRect.right));
    expect(tester.takeException(), isNull);
  });

  testWidgets('多服务端支持点击按服务端筛选、再次点击恢复全部及无域空态', (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    final state = AppState(bridge: CoreBridge(), platform: PlatformService());
    state.status = const AppStatus(
      nodeId: 'node_1234567890abcdef',
      nickname: '测试终端',
      publicProfileToken: 'pub_tok_demo',
      lanOpen: false,
      version: '1.0.0-rc1',
      servers: [
        ServerStatus(
          serverId: 's1',
          name: 'node-alpha.example.com',
          baseUrl: 'https://node-alpha.example.com',
          connected: true,
          capabilities: ServerCapabilities(relayEnabled: true),
          domains: ['team-alpha'],
        ),
        ServerStatus(
          serverId: 's2',
          name: 'node-beta.example.com',
          baseUrl: 'https://node-beta.example.com',
          connected: true,
          capabilities: ServerCapabilities(relayEnabled: false),
          domains: ['team-beta'],
        ),
        ServerStatus(
          serverId: 's3',
          name: 'node-empty.example.com',
          baseUrl: 'https://node-empty.example.com',
          connected: false,
          capabilities: ServerCapabilities(relayEnabled: false),
          domains: [],
        ),
      ],
    );
    state.domains = const [
      DomainView(
        serverId: 's1',
        serverName: 'node-alpha.example.com',
        domainName: 'team-alpha',
        hasPassword: true,
        peers: [],
        shares: [],
      ),
      DomainView(
        serverId: 's2',
        serverName: 'node-beta.example.com',
        domainName: 'team-beta',
        hasPassword: false,
        peers: [],
        shares: [],
      ),
    ];

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(body: DomainsScreen(state: state, onOpenShareUrl: (_) {})),
      ),
    );
    await tester.pumpAndSettle();

    // 默认显示全部服务端的域
    expect(find.text('team-alpha'), findsOneWidget);
    expect(find.text('team-beta'), findsOneWidget);

    // 点击 s1 只显示 team-alpha
    await tester.tap(find.byKey(const ValueKey('server_filter_s1')));
    await tester.pumpAndSettle();
    expect(find.text('team-alpha'), findsOneWidget);
    expect(find.text('team-beta'), findsNothing);

    // 点击 s2 切换为只显示 team-beta
    await tester.tap(find.byKey(const ValueKey('server_filter_s2')));
    await tester.pumpAndSettle();
    expect(find.text('team-alpha'), findsNothing);
    expect(find.text('team-beta'), findsOneWidget);

    // 再次点击 s2 取消过滤，恢复显示全部
    await tester.tap(find.byKey(const ValueKey('server_filter_s2')));
    await tester.pumpAndSettle();
    expect(find.text('team-alpha'), findsOneWidget);
    expect(find.text('team-beta'), findsOneWidget);

    // 点击暂无域的 s3 显示空态，点击「显示全部」恢复
    await tester.tap(find.byKey(const ValueKey('server_filter_s3')));
    await tester.pumpAndSettle();
    expect(find.text('「node-empty.example.com」暂无已加入的域'), findsOneWidget);
    expect(find.text('team-alpha'), findsNothing);

    await tester.tap(find.text('显示全部'));
    await tester.pumpAndSettle();
    expect(find.text('team-alpha'), findsOneWidget);
    expect(find.text('team-beta'), findsOneWidget);
  });

  testWidgets('服务端按钮右侧删除图标弹出与设置页一致的确认弹窗并支持删除与筛选复位', (tester) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    const servers = [
      ServerStatus(
        serverId: 's1',
        name: 'very-long-server-name.mshare.gwkang.dpdns.org:8443',
        baseUrl: 'https://very-long-server-name.mshare.gwkang.dpdns.org:8443',
        connected: true,
        capabilities: ServerCapabilities(relayEnabled: false),
        domains: ['team-alpha'],
      ),
      ServerStatus(
        serverId: 's2',
        name: 'backup-node.example.com',
        baseUrl: 'https://backup-node.example.com',
        connected: true,
        capabilities: ServerCapabilities(relayEnabled: true),
        domains: ['team-beta'],
      ),
    ];
    const domains = [
      DomainView(
        serverId: 's1',
        serverName: 'very-long-server-name.mshare.gwkang.dpdns.org:8443',
        domainName: 'team-alpha',
        hasPassword: true,
        peers: [],
        shares: [],
      ),
      DomainView(
        serverId: 's2',
        serverName: 'backup-node.example.com',
        domainName: 'team-beta',
        hasPassword: false,
        peers: [],
        shares: [],
      ),
    ];

    final fakeApi = _FakeDomainsApiClient(servers: List.of(servers), domains: List.of(domains));
    final state = AppState(bridge: CoreBridge(), platform: PlatformService())
      ..api = fakeApi
      ..status = await fakeApi.getStatus()
      ..domains = List.of(domains);

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: AnimatedBuilder(
          animation: state,
          builder: (_, _) => Scaffold(
            body: DomainsScreen(state: state, onOpenShareUrl: (_) {}),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);

    // 先选中 s1 进行筛选
    await tester.tap(find.byKey(const ValueKey('server_filter_s1')));
    await tester.pumpAndSettle();
    expect(find.text('team-alpha'), findsOneWidget);
    expect(find.text('team-beta'), findsNothing);

    // 点击 s1 右侧删除按钮 -> 弹出确认框，且不取消当前筛选
    await tester.tap(find.byKey(const ValueKey('server_delete_s1')));
    await tester.pumpAndSettle();
    expect(find.text('移除服务端'), findsOneWidget);
    expect(
      find.text('确定移除服务端「very-long-server-name.mshare.gwkang.dpdns.org:8443」吗？移除后该服务端上的域连接将被断开。'),
      findsOneWidget,
    );

    // 点击「取消」不执行删除，筛选状态保持不变
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();
    expect(fakeApi.removedServerIds, isEmpty);
    expect(find.byKey(const ValueKey('server_chip_s1')), findsOneWidget);
    expect(find.text('team-alpha'), findsOneWidget);
    expect(find.text('team-beta'), findsNothing);

    // 再次点击删除并「确认移除」-> 删除 s1，筛选自动复位并展示剩余服务端的域
    await tester.tap(find.byKey(const ValueKey('server_delete_s1')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('确认移除'));
    await tester.pumpAndSettle();

    expect(fakeApi.removedServerIds, ['s1']);
    expect(find.byKey(const ValueKey('server_chip_s1')), findsNothing);
    expect(find.byKey(const ValueKey('server_chip_s2')), findsOneWidget);
    expect(find.text('team-alpha'), findsNothing);
    expect(find.text('team-beta'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('未发布分享展示迁移提示条、单条与批量重新发布弹窗及空链接弹窗无溢出', (tester) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    final state = buildPopulatedState();
    state.shares = const [
      LocalShare(
        shareId: 'sh_orphan_1',
        kind: 'file',
        title: 'zeekr-control-1.3.3-arm64-v8a.apk',
        totalSize: 11314135,
        fileCount: 1,
        visibilityMode: 'link_only',
        e2eeEnabled: false,
        hasPasscode: false,
        requireDomainAuth: false,
        publicProfileVisible: false,
        ttlPreset: 'never',
        status: 'active',
        createdAt: 1700000000000,
        targets: [],
      ),
      LocalShare(
        shareId: 'sh_orphan_2',
        kind: 'text',
        title: '旧域同步说明',
        totalSize: 512,
        fileCount: 1,
        visibilityMode: 'all_domains',
        e2eeEnabled: true,
        hasPasscode: false,
        requireDomainAuth: false,
        publicProfileVisible: false,
        ttlPreset: '7d',
        status: 'active',
        createdAt: 1700000001000,
        targets: [],
      ),
    ];

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(body: MySharesScreen(state: state)),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('banner_unpublished_shares')), findsOneWidget);
    expect(find.byKey(const Key('btn_batch_republish')), findsOneWidget);
    expect(find.byKey(const Key('btn_cleanup_unpublished')), findsOneWidget);
    expect(find.text('未发布'), findsNWidgets(2));
    expect(find.text('无有效链接'), findsNWidgets(2));
    expect(find.text('重新发布'), findsNWidgets(2));
    expect(find.text('链接与二维码'), findsNothing);

    // 打开单条重新发布弹窗
    await tester.tap(find.text('重新发布').first);
    await tester.pumpAndSettle();
    expect(find.text('重新发布分享'), findsOneWidget);
    expect(find.text('立即重新发布'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();

    // 打开批量重新发布弹窗
    await tester.tap(find.byKey(const Key('btn_batch_republish')));
    await tester.pumpAndSettle();
    expect(find.text('批量重新发布分享'), findsOneWidget);
    expect(find.text('重新发布 (2)'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();

    // 空 URL 的 UrlSummaryDialog 应显示无有效链接提示而非绿勾成功文案
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(
          body: UrlSummaryDialog(
            title: 'zeekr-control-1.3.3-arm64-v8a.apk',
            urls: const [],
            onRepublish: () {},
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('暂无有效分享链接：zeekr-control-1.3.3-arm64-v8a.apk'), findsOneWidget);
    expect(find.text('已生成分享链接：zeekr-control-1.3.3-arm64-v8a.apk'), findsNothing);
    expect(find.text('重新发布'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('移除服务端确认框提示受影响本地分享且默认保留不删除', (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    final state = buildPopulatedState();
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        home: Scaffold(body: SettingsScreen(state: state)),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.byTooltip('删除服务端'));
    await tester.pumpAndSettle();

    expect(find.text('移除服务端'), findsOneWidget);
    expect(find.textContaining('有 1 条本地分享仅发布在该服务端上'), findsOneWidget);
    final checkbox = tester.widget<CheckboxListTile>(
      find.byKey(const Key('checkbox_delete_orphan_shares')),
    );
    expect(checkbox.value, isFalse);
    expect(tester.takeException(), isNull);
  });
}
