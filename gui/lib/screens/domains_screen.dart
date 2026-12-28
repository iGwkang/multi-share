import 'package:flutter/material.dart';

import '../models/models.dart';
import '../state/app_state.dart';
import '../theme/app_theme.dart';
import '../widgets/ui_kit.dart';

/// 域与发现页：展示服务端（含转发能力徽标）、已加入域、在线节点与可见分享。
class DomainsScreen extends StatefulWidget {
  final AppState state;
  final void Function(String url) onOpenShareUrl;

  const DomainsScreen({
    super.key,
    required this.state,
    required this.onOpenShareUrl,
  });

  @override
  State<DomainsScreen> createState() => _DomainsScreenState();
}

class _DomainsScreenState extends State<DomainsScreen> {
  String _keyword = '';
  String _kindFilter = 'all';
  String? _selectedServerId;

  Future<void> _showAddServerDialog() async {
    final urlCtrl = TextEditingController();
    final nameCtrl = TextEditingController();
    final tokenCtrl = TextEditingController();
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Row(
          children: [
            Icon(Icons.dns_rounded, size: 22),
            SizedBox(width: 10),
            Text('添加自部署服务端'),
          ],
        ),
        content: SizedBox(
          width: 440,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: urlCtrl,
                decoration: const InputDecoration(
                  labelText: '服务端地址',
                  hintText: 'https://share.example.com',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: nameCtrl,
                decoration: const InputDecoration(
                  labelText: '别名（可选）',
                  hintText: '例如 公司内网 / 家用 NAS',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: tokenCtrl,
                decoration: const InputDecoration(
                  labelText: '接入密钥 X-Server-Token（可选）',
                ),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('取消')),
          FilledButton(onPressed: () => Navigator.of(ctx).pop(true), child: const Text('确认添加')),
        ],
      ),
    );
    if (ok == true && urlCtrl.text.trim().isNotEmpty) {
      try {
        await widget.state.api?.addServer(
          url: urlCtrl.text.trim(),
          name: nameCtrl.text.trim(),
          token: tokenCtrl.text.trim(),
        );
        await widget.state.refreshAll();
      } catch (e) {
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('添加失败：$e')));
      }
    }
    urlCtrl.dispose();
    nameCtrl.dispose();
    tokenCtrl.dispose();
  }

  Future<void> _confirmRemoveServer(ServerStatus server) async {
    final orphanCount = widget.state.shares.where((s) => s.isOnlyOnServer(server.serverId)).length;
    final res = await showConfirmRemoveServerDialog(
      context,
      server.name,
      orphanShareCount: orphanCount,
    );
    if (!res.confirmed) return;
    try {
      await widget.state.api?.removeServer(
        server.serverId,
        deleteOrphanShares: res.deleteOrphanShares,
      );
      if (mounted && _selectedServerId == server.serverId) {
        setState(() => _selectedServerId = null);
      }
      await widget.state.refreshAll();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('移除失败：$e')));
    }
  }

  String _formatServerLabel(ServerStatus s) {
    final name = s.name.trim();
    final url = s.baseUrl.trim();
    if (name.isEmpty || name == url) return url;
    final uri = Uri.tryParse(url);
    if (uri != null && uri.authority == name) return url;
    return '$name ($url)';
  }

  Future<void> _showJoinDomainDialog() async {
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    if (servers.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('请先添加一个服务端')));
      return;
    }
    var selectedServer = _selectedServerId != null &&
            servers.any((s) => s.serverId == _selectedServerId)
        ? _selectedServerId!
        : servers.first.serverId;
    final domCtrl = TextEditingController();
    final pwdCtrl = TextEditingController();
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setLocal) => AlertDialog(
          title: const Row(
            children: [
              Icon(Icons.group_add_rounded, size: 22),
              SizedBox(width: 10),
              Text('加入或创建域'),
            ],
          ),
          content: SizedBox(
            width: 440,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                DropdownButtonFormField<String>(
                  initialValue: selectedServer,
                  isExpanded: true,
                  decoration: const InputDecoration(labelText: '目标服务端'),
                  items: servers
                      .map(
                        (s) => DropdownMenuItem(
                          value: s.serverId,
                          child: Text(
                            _formatServerLabel(s),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                      )
                      .toList(),
                  onChanged: (v) => setLocal(() => selectedServer = v ?? selectedServer),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: domCtrl,
                  decoration: const InputDecoration(
                    labelText: '域名称',
                    hintText: '例如 my-team 或 dev-sync',
                  ),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: pwdCtrl,
                  obscureText: true,
                  decoration: const InputDecoration(
                    labelText: '域密码（留空表示无密码公开域）',
                  ),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('取消')),
            FilledButton(onPressed: () => Navigator.of(ctx).pop(true), child: const Text('加入域')),
          ],
        ),
      ),
    );
    if (ok == true && domCtrl.text.trim().isNotEmpty) {
      try {
        await widget.state.api?.joinDomain(
          server: selectedServer,
          domain: domCtrl.text.trim(),
          password: pwdCtrl.text,
        );
        await widget.state.refreshAll();
      } catch (e) {
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('加入失败：$e')));
      }
    }
    domCtrl.dispose();
    pwdCtrl.dispose();
  }

  Widget _buildFilterChip(String value, String label) {
    final c = AppColors.of(context);
    final selected = _kindFilter == value;
    return ChoiceChip(
      label: Text(label),
      selected: selected,
      showCheckmark: false,
      labelStyle: Theme.of(context).textTheme.labelMedium?.copyWith(
            color: selected ? c.accent : c.textSecondary,
            fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
          ),
      selectedColor: c.accent.withValues(alpha: 0.14),
      side: BorderSide(color: selected ? c.accent.withValues(alpha: 0.45) : c.border),
      onSelected: (_) => setState(() => _kindFilter = value),
    );
  }

  Widget _buildServerChip(BuildContext context, ServerStatus s, {required bool selected}) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final relayText = s.capabilities.relayEnabled ? '中转开' : '仅 P2P';

    return Material(
      key: ValueKey('server_chip_${s.serverId}'),
      color: selected ? c.accent.withValues(alpha: 0.14) : c.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(10),
        side: BorderSide(
          color: selected ? c.accent.withValues(alpha: 0.5) : c.border,
        ),
      ),
      clipBehavior: Clip.antiAlias,
      child: IntrinsicHeight(
        child: Row(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Flexible(
              child: Semantics(
                button: true,
                selected: selected,
                child: Tooltip(
                  message: selected
                      ? '${s.baseUrl}\n已筛选该服务端，再次点击显示全部'
                      : '${s.baseUrl}\n点击仅显示该服务端的域',
                  child: InkWell(
                    key: ValueKey('server_filter_${s.serverId}'),
                    onTap: () => setState(() {
                      _selectedServerId = selected ? null : s.serverId;
                    }),
                    hoverColor: c.accent.withValues(alpha: 0.08),
                    splashColor: c.accent.withValues(alpha: 0.14),
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(11, 6, 9, 6),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Container(
                            width: 7,
                            height: 7,
                            decoration: BoxDecoration(
                              shape: BoxShape.circle,
                              color: s.connected ? c.success : c.textMuted,
                            ),
                          ),
                          const SizedBox(width: 8),
                          Flexible(
                            child: Text(
                              s.name,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: textTheme.labelLarge?.copyWith(
                                fontWeight: FontWeight.w600,
                                color: selected ? c.accent : c.textPrimary,
                              ),
                            ),
                          ),
                          const SizedBox(width: 8),
                          StatusPill(
                            label: relayText,
                            tone: s.capabilities.relayEnabled ? PillTone.success : PillTone.neutral,
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
            ),
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 6),
              child: VerticalDivider(
                width: 1,
                thickness: 1,
                color: selected ? c.accent.withValues(alpha: 0.3) : c.border,
              ),
            ),
            Tooltip(
              message: '删除服务端',
              child: InkWell(
                key: ValueKey('server_delete_${s.serverId}'),
                onTap: () => _confirmRemoveServer(s),
                hoverColor: c.dangerSoft,
                splashColor: c.dangerSoft,
                child: Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 9),
                  child: Center(
                    child: Icon(
                      Icons.delete_outline_rounded,
                      size: 16,
                      color: c.dangerText,
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    final domains = widget.state.domains;
    final selectedServerId = _selectedServerId != null &&
            servers.any((s) => s.serverId == _selectedServerId)
        ? _selectedServerId
        : null;
    final selectedServer = selectedServerId == null
        ? null
        : servers.firstWhere((s) => s.serverId == selectedServerId);
    final visibleDomains = selectedServerId == null
        ? domains
        : domains.where((d) => d.serverId == selectedServerId).toList();

    return Padding(
      padding: const EdgeInsets.fromLTRB(24, 22, 24, 20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          PageHeader(
            title: '域与发现',
            subtitle: '浏览已连接服务端、同域在线设备与可访问共享资源',
            trailing: Wrap(
              spacing: 8,
              runSpacing: 8,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                IconButton(
                  tooltip: '刷新域与分享',
                  icon: const Icon(Icons.refresh_rounded, size: 19),
                  onPressed: () => widget.state.refreshAll(),
                ),
                OutlinedButton.icon(
                  onPressed: _showAddServerDialog,
                  icon: const Icon(Icons.dns_outlined, size: 17),
                  label: const Text('添加服务端'),
                ),
                FilledButton.tonalIcon(
                  onPressed: _showJoinDomainDialog,
                  icon: const Icon(Icons.group_add_outlined, size: 18),
                  label: const Text('加入域'),
                ),
              ],
            ),
          ),

          // 已接入服务端状态条（点击可按服务端筛选，再次点击恢复全部；右侧可直接删除服务端）
          if (servers.isNotEmpty) ...[
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: servers
                  .map(
                    (s) => _buildServerChip(
                      context,
                      s,
                      selected: selectedServerId == s.serverId,
                    ),
                  )
                  .toList(),
            ),
            const SizedBox(height: 14),
          ],

          // 搜索与类型筛选栏
          if (domains.isNotEmpty) ...[
            Wrap(
              spacing: 10,
              runSpacing: 10,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                SizedBox(
                  width: 280,
                  child: TextField(
                    decoration: const InputDecoration(
                      hintText: '搜索域内分享标题…',
                      prefixIcon: Icon(Icons.search_rounded, size: 19),
                    ),
                    onChanged: (v) => setState(() => _keyword = v.trim().toLowerCase()),
                  ),
                ),
                Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    _buildFilterChip('all', '全部'),
                    _buildFilterChip('file', '文件'),
                    _buildFilterChip('folder', '文件夹'),
                    _buildFilterChip('text', '纯文本'),
                  ],
                ),
              ],
            ),
            const SizedBox(height: 16),
          ],

          // 域列表或空状态引导
          Expanded(
            child: domains.isEmpty
                ? EmptyStateView(
                    icon: servers.isEmpty ? Icons.dns_outlined : Icons.hub_outlined,
                    title: servers.isEmpty ? '开始配置你的第一个服务端' : '尚未加入任何共享域',
                    description: servers.isEmpty
                        ? '添加自部署 mshare-server 地址后，即可跨设备发现节点并加密分享文件与文本。'
                        : '加入或创建一个域，同域成员上线后可实时发现彼此并共享资源。',
                    action: Wrap(
                      spacing: 10,
                      runSpacing: 8,
                      alignment: WrapAlignment.center,
                      children: [
                        if (servers.isEmpty)
                          FilledButton.icon(
                            onPressed: _showAddServerDialog,
                            icon: const Icon(Icons.dns_rounded, size: 18),
                            label: const Text('添加服务端'),
                          )
                        else
                          FilledButton.icon(
                            onPressed: _showJoinDomainDialog,
                            icon: const Icon(Icons.group_add_rounded, size: 18),
                            label: const Text('加入或创建域'),
                          ),
                      ],
                    ),
                  )
                : visibleDomains.isEmpty
                    ? EmptyStateView(
                        icon: Icons.hub_outlined,
                        title: '「${selectedServer?.name ?? ''}」暂无已加入的域',
                        description: '可以在该服务端加入或创建域，或再次点击上方服务端按钮查看全部域。',
                        action: Wrap(
                          spacing: 10,
                          runSpacing: 8,
                          alignment: WrapAlignment.center,
                          children: [
                            OutlinedButton.icon(
                              onPressed: () => setState(() => _selectedServerId = null),
                              icon: const Icon(Icons.filter_alt_off_outlined, size: 18),
                              label: const Text('显示全部'),
                            ),
                            FilledButton.icon(
                              onPressed: _showJoinDomainDialog,
                              icon: const Icon(Icons.group_add_rounded, size: 18),
                              label: const Text('加入或创建域'),
                            ),
                          ],
                        ),
                      )
                    : ListView.separated(
                        itemCount: visibleDomains.length,
                        separatorBuilder: (_, _) => const SizedBox(height: 14),
                        itemBuilder: (ctx, i) {
                          final d = visibleDomains[i];
                          final filteredShares = d.shares.where((sh) {
                            if (_kindFilter != 'all') {
                              if (_kindFilter == 'file' && sh.kind != 'file' && sh.kind != 'multi_file') {
                                return false;
                              } else if (_kindFilter != 'file' && sh.kind != _kindFilter) {
                                return false;
                              }
                            }
                            if (_keyword.isNotEmpty && !sh.title.toLowerCase().contains(_keyword)) {
                              return false;
                            }
                            return true;
                          }).toList();

                          return _DomainCard(
                            key: ValueKey('${d.serverId}:${d.domainName}'),
                            domain: d,
                            filteredShares: filteredShares,
                            onLeave: () async {
                              await widget.state.api?.leaveDomain(
                                server: d.serverId,
                                domain: d.domainName,
                              );
                              await widget.state.refreshAll();
                            },
                            shareRowBuilder: (share) => _buildShareRow(ctx, share),
                          );
                    },
                  ),
          ),
        ],
      ),
    );
  }

  Widget _buildShareRow(BuildContext context, DomainShareView sh) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final title = sh.e2eeEnabled && sh.title.isEmpty ? '加密分享（E2EE）' : sh.title;
    final statusLabel = sh.publisherOnline ? '发布端在线' : (sh.textCached ? '文本已暂存' : '发布端离线');
    final statusTone = sh.publisherOnline
        ? PillTone.success
        : (sh.textCached ? PillTone.e2ee : PillTone.neutral);

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 10),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.center,
        children: [
          FileKindBadge(kind: sh.kind, size: 38),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Wrap(
                  spacing: 7,
                  runSpacing: 4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Text(
                      title,
                      style: textTheme.titleSmall,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                    if (sh.e2eeEnabled) const StatusPill(label: 'E2EE', tone: PillTone.e2ee),
                    if (sh.hasPasscode)
                      const StatusPill(label: '需提取码', tone: PillTone.warning, icon: Icons.key_rounded),
                  ],
                ),
                const SizedBox(height: 4),
                Wrap(
                  spacing: 10,
                  runSpacing: 4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Text(
                      '发布者：${sh.nickname}',
                      style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                    ),
                    Text(
                      formatBytes(sh.totalSize),
                      style: AppTypography.tabular(textTheme.bodySmall!.copyWith(color: c.textSecondary)),
                    ),
                    StatusPill(label: statusLabel, tone: statusTone, showDot: true),
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(width: 12),
          FilledButton.tonal(
            onPressed: () => widget.onOpenShareUrl(sh.shareBaseUrl),
            child: const Text('预览 / 下载'),
          ),
        ],
      ),
    );
  }
}

/// 域卡片容器：将头部悬停反馈限制在分隔线以上，补充折叠指示箭头并保持退出图标语义克制。
class _DomainCard extends StatefulWidget {
  final DomainView domain;
  final List<DomainShareView> filteredShares;
  final Future<void> Function() onLeave;
  final Widget Function(DomainShareView share) shareRowBuilder;

  const _DomainCard({
    super.key,
    required this.domain,
    required this.filteredShares,
    required this.onLeave,
    required this.shareRowBuilder,
  });

  @override
  State<_DomainCard> createState() => _DomainCardState();
}

class _DomainCardState extends State<_DomainCard> {
  bool _expanded = true;
  bool _headerHovered = false;

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final d = widget.domain;
    final filteredShares = widget.filteredShares;

    return Material(
      color: c.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(14),
        side: BorderSide(color: _headerHovered ? c.borderStrong : c.border),
      ),
      clipBehavior: Clip.antiAlias,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          InkWell(
            onTap: () => setState(() => _expanded = !_expanded),
            onHover: (hovered) {
              if (_headerHovered != hovered) {
                setState(() => _headerHovered = hovered);
              }
            },
            hoverColor: c.accent.withValues(alpha: 0.045),
            highlightColor: c.accent.withValues(alpha: 0.06),
            splashColor: c.accent.withValues(alpha: 0.08),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(18, 13, 12, 13),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.center,
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Wrap(
                          spacing: 8,
                          runSpacing: 6,
                          crossAxisAlignment: WrapCrossAlignment.center,
                          children: [
                            Text(d.domainName, style: textTheme.titleMedium),
                            StatusPill(label: d.serverName, tone: PillTone.neutral, truncate: true),
                            if (d.hasPassword)
                              const StatusPill(
                                label: '加密域',
                                tone: PillTone.e2ee,
                                icon: Icons.lock_outline_rounded,
                              ),
                          ],
                        ),
                        const SizedBox(height: 4),
                        Text(
                          '在线节点 ${d.peers.length} · 可见分享 ${filteredShares.length}',
                          style: AppTypography.tabular(
                            textTheme.bodySmall!.copyWith(color: c.textSecondary),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 8),
                  AnimatedRotation(
                    turns: _expanded ? 0.5 : 0.0,
                    duration: const Duration(milliseconds: 180),
                    curve: Curves.easeOutCubic,
                    child: Icon(
                      Icons.expand_more_rounded,
                      size: 20,
                      color: _headerHovered ? c.textPrimary : c.textMuted,
                    ),
                  ),
                  const SizedBox(width: 2),
                  IconButton(
                    tooltip: '退出域',
                    style: IconButton.styleFrom(
                      foregroundColor: c.textSecondary,
                      hoverColor: c.dangerSoft,
                      highlightColor: c.dangerSoft,
                      visualDensity: VisualDensity.compact,
                    ),
                    icon: const Icon(Icons.logout_rounded, size: 18),
                    onPressed: widget.onLeave,
                  ),
                ],
              ),
            ),
          ),
          AnimatedCrossFade(
            firstChild: const SizedBox(width: double.infinity),
            secondChild: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Divider(height: 1, thickness: 1, color: c.border),
                Padding(
                  padding: const EdgeInsets.fromLTRB(18, 14, 18, 16),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      if (d.peers.isNotEmpty) ...[
                        Align(
                          alignment: Alignment.centerLeft,
                          child: Wrap(
                            spacing: 6,
                            runSpacing: 6,
                            children: d.peers
                                .map(
                                  (p) => StatusPill(
                                    label: '${p.nickname} (${p.platform})',
                                    icon: platformIcon(p.platform),
                                    tone: PillTone.success,
                                  ),
                                )
                                .toList(),
                          ),
                        ),
                        const SizedBox(height: 12),
                        Divider(height: 1, thickness: 1, color: c.border.withValues(alpha: 0.65)),
                        const SizedBox(height: 8),
                      ],
                      if (filteredShares.isEmpty)
                        Padding(
                          padding: const EdgeInsets.symmetric(vertical: 14),
                          child: Center(
                            child: Text(
                              '当前域暂无符合筛选条件的分享条目',
                              style: textTheme.bodySmall?.copyWith(color: c.textMuted),
                            ),
                          ),
                        )
                      else
                        Column(
                          children: [
                            for (var idx = 0; idx < filteredShares.length; idx++) ...[
                              if (idx > 0) Divider(color: c.border.withValues(alpha: 0.7)),
                              widget.shareRowBuilder(filteredShares[idx]),
                            ],
                          ],
                        ),
                    ],
                  ),
                ),
              ],
            ),
            crossFadeState: _expanded ? CrossFadeState.showSecond : CrossFadeState.showFirst,
            duration: const Duration(milliseconds: 180),
            sizeCurve: Curves.easeOutCubic,
          ),
        ],
      ),
    );
  }
}
