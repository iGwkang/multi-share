import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../models/models.dart';
import '../state/app_state.dart';
import '../theme/app_theme.dart';
import '../widgets/publish_dialog.dart';
import '../widgets/ui_kit.dart';

/// 我的分享页：展示个人全部分享、未发布迁移重发、可见范围编辑、过期一键续期、源文件缺失/变更重绑与多服务端 URL 汇总。
class MySharesScreen extends StatefulWidget {
  final AppState state;
  final VoidCallback? onPublish;

  const MySharesScreen({
    super.key,
    required this.state,
    this.onPublish,
  });

  @override
  State<MySharesScreen> createState() => _MySharesScreenState();
}

class _MySharesScreenState extends State<MySharesScreen> {
  String _filter = 'all';

  String _expiryText(int? expiresAt) {
    if (expiresAt == null) return '永不过期';
    final dt = DateTime.fromMillisecondsSinceEpoch(expiresAt);
    final diff = dt.difference(DateTime.now());
    if (diff.isNegative) return '已过期';
    if (diff.inDays > 0) return '剩余 ${diff.inDays} 天';
    if (diff.inHours > 0) return '剩余 ${diff.inHours} 小时';
    return '即将过期';
  }

  bool _isSourceError(LocalShare s) {
    final iosStale = widget.state.iosStaleShareIds.contains(s.shareId);
    return s.status == 'source_missing' || s.status == 'source_modified' || iosStale;
  }

  bool _isUnpublished(LocalShare s) => s.isUnpublished;

  bool _needsAttention(LocalShare s) => _isSourceError(s) || _isUnpublished(s);

  String _serverDisplayName(String serverId) {
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    for (final sv in servers) {
      if (sv.serverId == serverId) return sv.name;
    }
    return serverId;
  }

  List<ShareURL> _buildGroupedShareURLs(LocalShare s) {
    final grouped = <String, ({ShareTarget first, List<String> domains})>{};
    for (final t in s.targets) {
      final key = '${t.serverId}|${t.shareUrl}';
      final entry = grouped[key];
      if (entry == null) {
        grouped[key] = (
          first: t,
          domains: t.domainName.isNotEmpty ? [t.domainName] : <String>[],
        );
      } else if (t.domainName.isNotEmpty && !entry.domains.contains(t.domainName)) {
        entry.domains.add(t.domainName);
      }
    }
    return grouped.values.map((entry) {
      final baseName = _serverDisplayName(entry.first.serverId);
      final label = entry.domains.isEmpty ? baseName : '$baseName (${entry.domains.join(', ')})';
      return ShareURL(
        serverId: entry.first.serverId,
        serverName: label,
        shareToken: entry.first.shareToken,
        shareBaseUrl: entry.first.shareBaseUrl,
        shareUrl: entry.first.shareUrl,
      );
    }).toList();
  }

  Future<void> _renew(BuildContext context, LocalShare s) async {
    final ttl = await showDialog<String>(
      context: context,
      builder: (ctx) => SimpleDialog(
        title: const Text('选择续期时长'),
        children: [
          for (final entry in const [
            ('1d', '延长 1 天'),
            ('3d', '延长 3 天'),
            ('7d', '延长 7 天'),
            ('30d', '延长 30 天'),
            ('never', '设为永不过期'),
          ])
            SimpleDialogOption(
              onPressed: () => Navigator.of(ctx).pop(entry.$1),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Text(entry.$2),
              ),
            ),
        ],
      ),
    );
    if (ttl == null) return;
    try {
      final res = await widget.state.api?.renewShare(shareId: s.shareId, ttlPreset: ttl);
      await widget.state.refreshAll();
      if (!context.mounted) return;
      final tip = (res?.rebuilt == true) ? '原墓碑已清理，已重新发布生成新链接。' : '续期成功，已保留原链接。';
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(tip)));
    } catch (e) {
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('续期失败：$e')));
    }
  }

  Future<void> _rebindSource(BuildContext context, LocalShare s) async {
    final files = await FilePicker.pickFiles(dialogTitle: '重新定位源文件');
    final paths = files.map((f) => f.path).whereType<String>().toList();
    if (paths.isEmpty) return;
    try {
      await widget.state.api?.rebindShareSource(s.shareId, paths);
      if (widget.state.platform.isIOS) {
        await widget.state.persistIOSBookmarksForShare(s.shareId, paths);
      }
      await widget.state.refreshAll();
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('已重新绑定源文件并同步')));
    } catch (e) {
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('重绑失败：$e')));
    }
  }

  Future<void> _confirmDelete(BuildContext context, LocalShare s) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (dctx) => AlertDialog(
        title: const Text('删除分享'),
        content: Text(
          s.isUnpublished
              ? '确定删除未发布的本地记录「${s.title}」吗？不会删除本机原始文件。'
              : '确定删除「${s.title}」吗？删除后原分享链接将立即失效，但不会删除本机原始文件。',
        ),
        actions: [
          TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: AppColors.of(dctx).danger),
            onPressed: () => Navigator.of(dctx).pop(true),
            child: const Text('确认删除'),
          ),
        ],
      ),
    );
    if (ok == true) {
      await widget.state.api?.deleteShare(s.shareId);
      await widget.state.refreshAll();
    }
  }

  Future<void> _confirmCleanupUnpublished(BuildContext context, List<LocalShare> unpublished) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (dctx) => AlertDialog(
        title: const Text('清理未发布记录'),
        content: Text('确定删除全部 ${unpublished.length} 条暂无有效链接的本地分享记录吗？仅清理本地记录，不会删除本机原始文件。'),
        actions: [
          TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: AppColors.of(dctx).danger),
            onPressed: () => Navigator.of(dctx).pop(true),
            child: const Text('确认清理'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    var deleted = 0;
    for (final s in unpublished) {
      try {
        await widget.state.api?.deleteShare(s.shareId);
        deleted++;
      } catch (_) {}
    }
    await widget.state.refreshAll();
    if (!context.mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('已清理 $deleted 条未发布记录')));
  }

  Future<void> _republishSingle(BuildContext context, LocalShare s) async {
    if (_isSourceError(s)) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('源文件缺失或已变更，请先点击「重选源文件」后再重新发布')),
      );
      return;
    }
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    final connectedServers = servers.where((sv) => sv.connected).toList();
    if (connectedServers.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('当前没有在线服务端，请先在「域与发现」添加并连接服务端')),
      );
      return;
    }

    final domains = widget.state.domains;
    final eligibleDomains = s.e2eeEnabled ? domains.where((d) => d.hasPassword).toList() : domains;

    var vis = s.visibilityMode;
    if (vis != 'link_only' && eligibleDomains.isEmpty) {
      vis = 'link_only';
    }
    final selectedServerIds = <String>{
      for (final sv in connectedServers) sv.serverId,
    };
    final selectedDomainKeys = <String>{
      if (vis == 'selected_domains')
        for (final d in eligibleDomains) '${d.serverId}::${d.domainName}',
    };
    final isExpired = _expiryText(s.expiresAt) == '已过期';
    var ttlPreset = isExpired ? (s.ttlPreset == 'custom' ? '7d' : s.ttlPreset) : '';
    var submitting = false;
    String? errorText;

    final result = await showDialog<PublishResult>(
      context: context,
      builder: (dctx) => StatefulBuilder(
        builder: (dctx, setLocal) {
          final c = AppColors.of(dctx);
          final textTheme = Theme.of(dctx).textTheme;
          return AlertDialog(
            title: Row(
              children: [
                Icon(Icons.publish_rounded, size: 21, color: c.accent),
                const SizedBox(width: 10),
                const Expanded(
                  child: Text('重新发布分享', overflow: TextOverflow.ellipsis),
                ),
              ],
            ),
            content: SizedBox(
              width: 500,
              child: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Container(
                      width: double.infinity,
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                      decoration: BoxDecoration(
                        color: c.surfaceRecessed,
                        borderRadius: BorderRadius.circular(10),
                        border: Border.all(color: c.border),
                      ),
                      child: Wrap(
                        spacing: 8,
                        runSpacing: 6,
                        crossAxisAlignment: WrapCrossAlignment.center,
                        children: [
                          Text(s.title, style: textTheme.titleSmall),
                          Text(formatBytes(s.totalSize), style: textTheme.bodySmall?.copyWith(color: c.textSecondary)),
                          if (s.e2eeEnabled)
                            const StatusPill(
                              label: 'E2EE',
                              tone: PillTone.e2ee,
                              icon: Icons.lock_outline_rounded,
                            ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 14),
                    DropdownButtonFormField<String>(
                      initialValue: vis,
                      isExpanded: true,
                      decoration: const InputDecoration(labelText: '发布可见范围'),
                      items: const [
                        DropdownMenuItem(
                          value: 'all_domains',
                          child: Text('全部已加入域', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'selected_domains',
                          child: Text('指定 (服务端, 域名)', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'link_only',
                          child: Text('仅链接可见（单独分享）', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                      ],
                      onChanged: submitting
                          ? null
                          : (v) => setLocal(() {
                                vis = v ?? vis;
                                errorText = null;
                              }),
                    ),
                    const SizedBox(height: 12),
                    if (vis != 'selected_domains') ...[
                      Text('目标服务端', style: textTheme.labelMedium?.copyWith(color: c.textSecondary)),
                      const SizedBox(height: 6),
                      Wrap(
                        spacing: 6,
                        runSpacing: 6,
                        children: servers.map((sv) {
                          return FilterChip(
                            label: Text(sv.connected ? sv.name : '${sv.name} (离线)'),
                            selected: selectedServerIds.contains(sv.serverId),
                            onSelected: (!sv.connected || submitting)
                                ? null
                                : (on) => setLocal(() {
                                      if (on) {
                                        selectedServerIds.add(sv.serverId);
                                      } else {
                                        selectedServerIds.remove(sv.serverId);
                                      }
                                      errorText = null;
                                    }),
                          );
                        }).toList(),
                      ),
                    ],
                    if (vis == 'selected_domains') ...[
                      Text('选择目标域', style: textTheme.labelMedium?.copyWith(color: c.textSecondary)),
                      const SizedBox(height: 6),
                      if (domains.isEmpty)
                        Text(
                          '当前尚未加入任何域，请先在「域与发现」加入域或改选「仅链接可见」。',
                          style: textTheme.bodySmall?.copyWith(color: c.warningText),
                        )
                      else
                        Wrap(
                          spacing: 6,
                          runSpacing: 6,
                          children: domains.map((d) {
                            final key = '${d.serverId}::${d.domainName}';
                            final disabled = s.e2eeEnabled && !d.hasPassword;
                            return FilterChip(
                              avatar: d.hasPassword ? const Icon(Icons.lock_outline_rounded, size: 15) : null,
                              label: Text('${d.serverName}/${d.domainName}'),
                              selected: !disabled && selectedDomainKeys.contains(key),
                              onSelected: (disabled || submitting)
                                  ? null
                                  : (on) => setLocal(() {
                                        if (on) {
                                          selectedDomainKeys.add(key);
                                        } else {
                                          selectedDomainKeys.remove(key);
                                        }
                                        errorText = null;
                                      }),
                            );
                          }).toList(),
                        ),
                      if (s.e2eeEnabled)
                        Padding(
                          padding: const EdgeInsets.only(top: 6),
                          child: Text(
                            'E2EE 加密分享仅支持发布到带密码的域或「仅链接可见」。',
                            style: textTheme.labelSmall?.copyWith(color: c.textMuted),
                          ),
                        ),
                    ],
                    const SizedBox(height: 12),
                    DropdownButtonFormField<String>(
                      initialValue: ttlPreset,
                      isExpanded: true,
                      decoration: const InputDecoration(labelText: '有效期设置'),
                      items: const [
                        DropdownMenuItem(value: '', child: Text('保持原有效期', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '1d', child: Text('1 天后过期', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '3d', child: Text('3 天后过期', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '7d', child: Text('7 天后过期', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '30d', child: Text('30 天后过期', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: 'never', child: Text('永不过期', maxLines: 1, overflow: TextOverflow.ellipsis)),
                      ],
                      onChanged: submitting ? null : (v) => setLocal(() => ttlPreset = v ?? ''),
                    ),
                    if (errorText != null) ...[
                      const SizedBox(height: 10),
                      Container(
                        width: double.infinity,
                        padding: const EdgeInsets.all(10),
                        decoration: BoxDecoration(
                          color: c.dangerSoft,
                          borderRadius: BorderRadius.circular(8),
                        ),
                        child: Text(errorText!, style: textTheme.bodySmall?.copyWith(color: c.dangerText)),
                      ),
                    ],
                  ],
                ),
              ),
            ),
            actions: [
              TextButton(
                onPressed: submitting ? null : () => Navigator.of(dctx).pop(),
                child: const Text('取消'),
              ),
              FilledButton.icon(
                onPressed: submitting
                    ? null
                    : () async {
                        if (vis == 'selected_domains' && selectedDomainKeys.isEmpty) {
                          setLocal(() => errorText = '请至少勾选一个目标域');
                          return;
                        }
                        if (vis != 'selected_domains' && selectedServerIds.isEmpty) {
                          setLocal(() => errorText = '请至少选择一个在线服务端');
                          return;
                        }
                        setLocal(() {
                          submitting = true;
                          errorText = null;
                        });
                        try {
                          final res = await widget.state.api?.republishShare(
                            RepublishShareOptions(
                              shareId: s.shareId,
                              visibilityMode: vis,
                              domains: vis == 'selected_domains' ? selectedDomainKeys.toList() : const [],
                              serverIds: vis == 'selected_domains' ? const [] : selectedServerIds.toList(),
                              ttlPreset: ttlPreset,
                            ),
                          );
                          if (!dctx.mounted) return;
                          Navigator.of(dctx).pop(res);
                        } catch (e) {
                          if (!dctx.mounted) return;
                          setLocal(() {
                            submitting = false;
                            errorText = e.toString();
                          });
                        }
                      },
                icon: submitting
                    ? const SizedBox(width: 15, height: 15, child: CircularProgressIndicator(strokeWidth: 2))
                    : const Icon(Icons.publish_rounded, size: 17),
                label: const Text('立即重新发布'),
              ),
            ],
          );
        },
      ),
    );

    if (result != null) {
      await widget.state.refreshAll();
      if (!context.mounted) return;
      await showDialog<void>(
        context: context,
        builder: (_) => UrlSummaryDialog(
          title: result.title,
          urls: result.urls,
          warnings: result.warnings,
        ),
      );
    }
  }

  Future<void> _republishBatch(BuildContext context, List<LocalShare> unpublished) async {
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    final connectedServers = servers.where((sv) => sv.connected).toList();
    if (connectedServers.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('当前没有在线服务端，请先在「域与发现」添加并连接服务端')),
      );
      return;
    }
    final domains = widget.state.domains;
    final selectedShareIds = <String>{
      for (final s in unpublished)
        if (!_isSourceError(s)) s.shareId,
    };
    final selectedServerIds = <String>{
      for (final sv in connectedServers) sv.serverId,
    };
    final selectedDomainKeys = <String>{};
    var vis = '';
    var ttlPreset = '';
    var submitting = false;
    String? errorText;

    final result = await showDialog<BatchRepublishResult>(
      context: context,
      builder: (dctx) => StatefulBuilder(
        builder: (dctx, setLocal) {
          final c = AppColors.of(dctx);
          final textTheme = Theme.of(dctx).textTheme;
          final hasOriginalSelectedDomains = unpublished.any(
            (s) => selectedShareIds.contains(s.shareId) && s.visibilityMode == 'selected_domains',
          );
          return AlertDialog(
            title: Row(
              children: [
                Icon(Icons.cloud_upload_outlined, size: 22, color: c.accent),
                const SizedBox(width: 10),
                const Expanded(
                  child: Text('批量重新发布分享', overflow: TextOverflow.ellipsis),
                ),
              ],
            ),
            content: SizedBox(
              width: 540,
              child: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Text(
                          '选择要重新发布的分享（已选 ${selectedShareIds.length}/${unpublished.length}）',
                          style: textTheme.labelMedium?.copyWith(color: c.textSecondary),
                        ),
                      ],
                    ),
                    const SizedBox(height: 8),
                    Material(
                      color: c.surfaceRecessed,
                      shape: RoundedRectangleBorder(
                        borderRadius: BorderRadius.circular(10),
                        side: BorderSide(color: c.border),
                      ),
                      clipBehavior: Clip.antiAlias,
                      child: ConstrainedBox(
                        constraints: const BoxConstraints(maxHeight: 200),
                        child: ListView.separated(
                          shrinkWrap: true,
                          itemCount: unpublished.length,
                          separatorBuilder: (_, _) => Divider(height: 1, color: c.border),
                          itemBuilder: (_, idx) {
                            final item = unpublished[idx];
                            final srcErr = _isSourceError(item);
                            return CheckboxListTile(
                              dense: true,
                              controlAffinity: ListTileControlAffinity.leading,
                              value: !srcErr && selectedShareIds.contains(item.shareId),
                              onChanged: (srcErr || submitting)
                                  ? null
                                  : (on) => setLocal(() {
                                        if (on == true) {
                                          selectedShareIds.add(item.shareId);
                                        } else {
                                          selectedShareIds.remove(item.shareId);
                                        }
                                        errorText = null;
                                      }),
                              title: Text(
                                item.title,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: textTheme.bodyMedium,
                              ),
                              subtitle: Text(
                                srcErr
                                    ? '源文件异常，请先单独重选源文件'
                                    : '${visibilityLabel(item.visibilityMode)} · ${formatBytes(item.totalSize)}${item.e2eeEnabled ? ' · E2EE' : ''}',
                                style: textTheme.labelSmall?.copyWith(
                                  color: srcErr ? c.dangerText : c.textMuted,
                                ),
                              ),
                            );
                          },
                        ),
                      ),
                    ),
                    const SizedBox(height: 14),
                    DropdownButtonFormField<String>(
                      initialValue: vis,
                      isExpanded: true,
                      decoration: const InputDecoration(labelText: '目标可见范围'),
                      items: const [
                        DropdownMenuItem(
                          value: '',
                          child: Text('沿用各分享原可见范围', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'all_domains',
                          child: Text('统一设为：全部已加入域', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'selected_domains',
                          child: Text('统一设为：指定 (服务端, 域名)', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'link_only',
                          child: Text('统一设为：仅链接可见（单独分享）', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                      ],
                      onChanged: submitting
                          ? null
                          : (v) => setLocal(() {
                                vis = v ?? '';
                                errorText = null;
                              }),
                    ),
                    if (vis == '' && hasOriginalSelectedDomains) ...[
                      const SizedBox(height: 6),
                      Text(
                        '提示：原「指定域」分享已无对应旧域，建议统一选择目标域或切换为「全部已加入域」/「仅链接可见」。',
                        style: textTheme.labelSmall?.copyWith(color: c.warningText),
                      ),
                    ],
                    const SizedBox(height: 12),
                    if (vis != 'selected_domains') ...[
                      Text('目标服务端', style: textTheme.labelMedium?.copyWith(color: c.textSecondary)),
                      const SizedBox(height: 6),
                      Wrap(
                        spacing: 6,
                        runSpacing: 6,
                        children: servers.map((sv) {
                          return FilterChip(
                            label: Text(sv.connected ? sv.name : '${sv.name} (离线)'),
                            selected: selectedServerIds.contains(sv.serverId),
                            onSelected: (!sv.connected || submitting)
                                ? null
                                : (on) => setLocal(() {
                                      if (on) {
                                        selectedServerIds.add(sv.serverId);
                                      } else {
                                        selectedServerIds.remove(sv.serverId);
                                      }
                                      errorText = null;
                                    }),
                          );
                        }).toList(),
                      ),
                    ],
                    if (vis == 'selected_domains') ...[
                      Text('目标域', style: textTheme.labelMedium?.copyWith(color: c.textSecondary)),
                      const SizedBox(height: 6),
                      if (domains.isEmpty)
                        Text(
                          '当前尚未加入任何域，请先在「域与发现」加入域或选择「仅链接可见」。',
                          style: textTheme.bodySmall?.copyWith(color: c.warningText),
                        )
                      else
                        Wrap(
                          spacing: 6,
                          runSpacing: 6,
                          children: domains.map((d) {
                            final key = '${d.serverId}::${d.domainName}';
                            return FilterChip(
                              avatar: d.hasPassword ? const Icon(Icons.lock_outline_rounded, size: 15) : null,
                              label: Text('${d.serverName}/${d.domainName}'),
                              selected: selectedDomainKeys.contains(key),
                              onSelected: submitting
                                  ? null
                                  : (on) => setLocal(() {
                                        if (on) {
                                          selectedDomainKeys.add(key);
                                        } else {
                                          selectedDomainKeys.remove(key);
                                        }
                                        errorText = null;
                                      }),
                            );
                          }).toList(),
                        ),
                    ],
                    const SizedBox(height: 12),
                    DropdownButtonFormField<String>(
                      initialValue: ttlPreset,
                      isExpanded: true,
                      decoration: const InputDecoration(labelText: '有效期设置'),
                      items: const [
                        DropdownMenuItem(value: '', child: Text('保持各分享原有效期（已过期条目将自动按原预设刷新）', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '1d', child: Text('统一设为 1 天', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '3d', child: Text('统一设为 3 天', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '7d', child: Text('统一设为 7 天', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: '30d', child: Text('统一设为 30 天', maxLines: 1, overflow: TextOverflow.ellipsis)),
                        DropdownMenuItem(value: 'never', child: Text('统一设为永不过期', maxLines: 1, overflow: TextOverflow.ellipsis)),
                      ],
                      onChanged: submitting ? null : (v) => setLocal(() => ttlPreset = v ?? ''),
                    ),
                    if (errorText != null) ...[
                      const SizedBox(height: 10),
                      Container(
                        width: double.infinity,
                        padding: const EdgeInsets.all(10),
                        decoration: BoxDecoration(
                          color: c.dangerSoft,
                          borderRadius: BorderRadius.circular(8),
                        ),
                        child: Text(errorText!, style: textTheme.bodySmall?.copyWith(color: c.dangerText)),
                      ),
                    ],
                  ],
                ),
              ),
            ),
            actions: [
              TextButton(
                onPressed: submitting ? null : () => Navigator.of(dctx).pop(),
                child: const Text('取消'),
              ),
              FilledButton.icon(
                onPressed: submitting
                    ? null
                    : () async {
                        if (selectedShareIds.isEmpty) {
                          setLocal(() => errorText = '请至少勾选一条要重新发布的分享');
                          return;
                        }
                        if (vis == 'selected_domains' && selectedDomainKeys.isEmpty) {
                          setLocal(() => errorText = '请至少勾选一个目标域');
                          return;
                        }
                        if (vis != 'selected_domains' && selectedServerIds.isEmpty) {
                          setLocal(() => errorText = '请至少选择一个在线服务端');
                          return;
                        }
                        setLocal(() {
                          submitting = true;
                          errorText = null;
                        });
                        try {
                          final res = await widget.state.api?.batchRepublishShares(
                            BatchRepublishOptions(
                              shareIds: selectedShareIds.toList(),
                              visibilityMode: vis,
                              domains: vis == 'selected_domains' ? selectedDomainKeys.toList() : const [],
                              serverIds: vis == 'selected_domains' ? const [] : selectedServerIds.toList(),
                              ttlPreset: ttlPreset,
                            ),
                          );
                          if (!dctx.mounted) return;
                          Navigator.of(dctx).pop(res);
                        } catch (e) {
                          if (!dctx.mounted) return;
                          setLocal(() {
                            submitting = false;
                            errorText = e.toString();
                          });
                        }
                      },
                icon: submitting
                    ? const SizedBox(width: 15, height: 15, child: CircularProgressIndicator(strokeWidth: 2))
                    : const Icon(Icons.publish_rounded, size: 17),
                label: Text('重新发布 (${selectedShareIds.length})'),
              ),
            ],
          );
        },
      ),
    );

    if (result != null) {
      await widget.state.refreshAll();
      if (!context.mounted) return;
      await _showBatchRepublishResultDialog(context, result);
    }
  }

  Future<void> _showBatchRepublishResultDialog(BuildContext context, BatchRepublishResult res) async {
    final allUrls = res.results.expand((item) => item.urls.map((u) => u.shareUrl)).toList();
    await showDialog<void>(
      context: context,
      builder: (dctx) {
        final c = AppColors.of(dctx);
        final textTheme = Theme.of(dctx).textTheme;
        return AlertDialog(
          title: Row(
            children: [
              Container(
                width: 34,
                height: 34,
                decoration: BoxDecoration(
                  color: res.failed == 0 ? c.successSoft : c.warningSoft,
                  borderRadius: BorderRadius.circular(9),
                ),
                child: Icon(
                  res.failed == 0 ? Icons.check_circle_outline_rounded : Icons.info_outline_rounded,
                  color: res.failed == 0 ? c.successText : c.warningText,
                  size: 20,
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  '批量重新发布完成（成功 ${res.succeeded}，失败 ${res.failed}）',
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ],
          ),
          content: SizedBox(
            width: 540,
            child: SingleChildScrollView(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  for (final item in res.results)
                    Container(
                      width: double.infinity,
                      margin: const EdgeInsets.only(bottom: 10),
                      padding: const EdgeInsets.all(12),
                      decoration: BoxDecoration(
                        color: c.surfaceRecessed,
                        borderRadius: BorderRadius.circular(10),
                        border: Border.all(
                          color: item.ok ? c.border : c.danger.withValues(alpha: 0.45),
                        ),
                      ),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Icon(
                                item.ok ? Icons.check_circle_rounded : Icons.error_outline_rounded,
                                size: 17,
                                color: item.ok ? c.successText : c.dangerText,
                              ),
                              const SizedBox(width: 8),
                              Expanded(
                                child: Text(
                                  item.title,
                                  style: textTheme.titleSmall,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ),
                            ],
                          ),
                          if (item.ok) ...[
                            const SizedBox(height: 6),
                            for (final u in item.urls)
                              Row(
                                children: [
                                  Expanded(
                                    child: SelectableText(
                                      '${u.serverName}: ${u.shareUrl}',
                                      style: AppTypography.mono(dctx, fontSize: 11.5, color: c.textSecondary),
                                    ),
                                  ),
                                  IconButton(
                                    tooltip: '复制链接',
                                    visualDensity: VisualDensity.compact,
                                    icon: const Icon(Icons.copy_rounded, size: 16),
                                    onPressed: () {
                                      Clipboard.setData(ClipboardData(text: u.shareUrl));
                                      ScaffoldMessenger.of(dctx).showSnackBar(
                                        const SnackBar(content: Text('已复制链接')),
                                      );
                                    },
                                  ),
                                ],
                              ),
                          ] else ...[
                            const SizedBox(height: 6),
                            Text(
                              item.error,
                              style: textTheme.bodySmall?.copyWith(color: c.dangerText),
                            ),
                          ],
                          for (final w in item.warnings)
                            Padding(
                              padding: const EdgeInsets.only(top: 4),
                              child: Text('提示：$w', style: textTheme.labelSmall?.copyWith(color: c.warningText)),
                            ),
                        ],
                      ),
                    ),
                ],
              ),
            ),
          ),
          actions: [
            if (allUrls.isNotEmpty)
              OutlinedButton.icon(
                onPressed: () {
                  Clipboard.setData(ClipboardData(text: allUrls.join('\n')));
                  ScaffoldMessenger.of(dctx).showSnackBar(
                    const SnackBar(content: Text('已复制全部新链接')),
                  );
                },
                icon: const Icon(Icons.copy_all_rounded, size: 18),
                label: const Text('复制全部链接'),
              ),
            FilledButton(
              onPressed: () => Navigator.of(dctx).pop(),
              child: const Text('完成'),
            ),
          ],
        );
      },
    );
  }

  Future<void> _editShare(BuildContext context, LocalShare s) async {
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    final titleCtrl = TextEditingController(text: s.title);
    final passCtrl = TextEditingController();
    final maxDlCtrl = TextEditingController(text: s.maxDownloads?.toString() ?? '');
    var vis = s.visibilityMode;
    var reqDomainAuth = s.requireDomainAuth;
    var pubProfile = s.publicProfileVisible;
    var clearPasscode = false;
    final selectedKeys = <String>{
      for (final t in s.targets)
        if (t.domainName.isNotEmpty) '${t.serverId}::${t.domainName}',
    };
    final selectedServerIds = <String>{
      if (s.targets.isNotEmpty)
        for (final t in s.targets) t.serverId
      else
        for (final sv in servers)
          if (sv.connected) sv.serverId,
    };
    String? errorText;

    final saved = await showDialog<bool>(
      context: context,
      builder: (dctx) => StatefulBuilder(
        builder: (dctx, setLocal) {
          final c = AppColors.of(dctx);
          final textTheme = Theme.of(dctx).textTheme;
          return AlertDialog(
            title: const Row(
              children: [
                Icon(Icons.edit_outlined, size: 21),
                SizedBox(width: 10),
                Text('编辑分享属性'),
              ],
            ),
            content: SizedBox(
              width: 480,
              child: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    TextField(
                      controller: titleCtrl,
                      decoration: const InputDecoration(labelText: '分享标题'),
                    ),
                    const SizedBox(height: 12),
                    DropdownButtonFormField<String>(
                      initialValue: vis,
                      isExpanded: true,
                      decoration: const InputDecoration(labelText: '可见范围'),
                      items: const [
                        DropdownMenuItem(
                          value: 'all_domains',
                          child: Text('全部已加入域', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'selected_domains',
                          child: Text('指定 (服务端, 域名)', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'link_only',
                          child: Text('仅链接可见（单独分享）', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                      ],
                      onChanged: (v) => setLocal(() {
                        vis = v ?? vis;
                        errorText = null;
                        if (vis == 'link_only') {
                          pubProfile = false;
                          reqDomainAuth = false;
                        }
                      }),
                    ),
                    if (vis != 'selected_domains' && servers.isNotEmpty) ...[
                      const SizedBox(height: 12),
                      Text('发布目标服务端', style: textTheme.labelMedium?.copyWith(color: c.textSecondary)),
                      const SizedBox(height: 6),
                      Wrap(
                        spacing: 6,
                        runSpacing: 6,
                        children: servers.map((sv) {
                          return FilterChip(
                            label: Text(sv.connected ? sv.name : '${sv.name} (离线)'),
                            selected: selectedServerIds.contains(sv.serverId),
                            onSelected: (on) => setLocal(() {
                              if (on) {
                                selectedServerIds.add(sv.serverId);
                              } else {
                                selectedServerIds.remove(sv.serverId);
                              }
                              errorText = null;
                            }),
                          );
                        }).toList(),
                      ),
                    ],
                    if (vis == 'selected_domains') ...[
                      const SizedBox(height: 10),
                      if (widget.state.domains.isEmpty)
                        Text(
                          '当前尚未加入任何域，请先加入域或切换为「仅链接可见」。',
                          style: textTheme.bodySmall?.copyWith(color: c.warningText),
                        )
                      else
                        Wrap(
                          spacing: 6,
                          runSpacing: 6,
                          children: widget.state.domains.map((d) {
                            final key = '${d.serverId}::${d.domainName}';
                            return FilterChip(
                              avatar: d.hasPassword ? const Icon(Icons.lock_outline_rounded, size: 15) : null,
                              label: Text('${d.serverName}/${d.domainName}'),
                              selected: selectedKeys.contains(key),
                              onSelected: (on) => setLocal(() {
                                if (on) {
                                  selectedKeys.add(key);
                                } else {
                                  selectedKeys.remove(key);
                                }
                                errorText = null;
                              }),
                            );
                          }).toList(),
                        ),
                    ],
                    const SizedBox(height: 12),
                    TextField(
                      controller: passCtrl,
                      decoration: InputDecoration(
                        labelText: s.hasPasscode ? '新提取码（留空保持不变）' : '设置提取码（可选）',
                      ),
                    ),
                    if (s.hasPasscode)
                      CheckboxListTile(
                        contentPadding: EdgeInsets.zero,
                        value: clearPasscode,
                        onChanged: (v) => setLocal(() => clearPasscode = v ?? false),
                        title: const Text('清除现有提取码', style: TextStyle(fontSize: 13)),
                      ),
                    const SizedBox(height: 10),
                    TextField(
                      controller: maxDlCtrl,
                      keyboardType: TextInputType.number,
                      decoration: const InputDecoration(
                        labelText: '最大下载次数（留空不限）',
                      ),
                    ),
                    const SizedBox(height: 6),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: const Text('打开链接时要求校验所属域密码', style: TextStyle(fontSize: 13.5)),
                      value: reqDomainAuth,
                      onChanged: vis == 'link_only' ? null : (v) => setLocal(() => reqDomainAuth = v),
                    ),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: const Text('显示在个人分享主页', style: TextStyle(fontSize: 13.5)),
                      value: pubProfile,
                      onChanged: (vis == 'link_only' || s.e2eeEnabled || reqDomainAuth)
                          ? null
                          : (v) => setLocal(() => pubProfile = v),
                    ),
                    if (errorText != null) ...[
                      const SizedBox(height: 8),
                      Text(errorText!, style: textTheme.bodySmall?.copyWith(color: c.dangerText)),
                    ],
                  ],
                ),
              ),
            ),
            actions: [
              TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
              FilledButton(
                onPressed: () {
                  if (vis == 'selected_domains' && selectedKeys.isEmpty) {
                    setLocal(() => errorText = '指定域模式下请至少选择一个目标域');
                    return;
                  }
                  if (vis != 'selected_domains' && servers.isNotEmpty && selectedServerIds.isEmpty) {
                    setLocal(() => errorText = '请至少选择一个目标服务端');
                    return;
                  }
                  Navigator.of(dctx).pop(true);
                },
                child: const Text('保存更新'),
              ),
            ],
          );
        },
      ),
    );

    if (saved == true) {
      String? passcodeOpt;
      if (clearPasscode) {
        passcodeOpt = '';
      } else if (passCtrl.text.trim().isNotEmpty) {
        passcodeOpt = passCtrl.text.trim();
      }
      final maxDl = int.tryParse(maxDlCtrl.text.trim());
      try {
        await widget.state.api?.updateShare(UpdateShareOptions(
          shareId: s.shareId,
          title: titleCtrl.text.trim().isEmpty ? s.title : titleCtrl.text.trim(),
          visibilityMode: vis,
          domains: vis == 'selected_domains' ? selectedKeys.toList() : const [],
          serverIds: (vis != 'selected_domains' && servers.isNotEmpty) ? selectedServerIds.toList() : null,
          passcode: passcodeOpt,
          requireDomainAuth: reqDomainAuth,
          maxDownloads: maxDl,
          publicProfileVisible: pubProfile,
        ));
        await widget.state.refreshAll();
        if (context.mounted) {
          ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('已保存并同步分享更新')));
        }
      } catch (e) {
        if (context.mounted) {
          ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('更新失败：$e')));
        }
      }
    }
    titleCtrl.dispose();
    passCtrl.dispose();
    maxDlCtrl.dispose();
  }

  void _showURLs(BuildContext context, LocalShare s) {
    final urls = _buildGroupedShareURLs(s);
    showDialog<void>(
      context: context,
      builder: (_) => UrlSummaryDialog(
        title: s.title,
        urls: urls,
        onRepublish: () => _republishSingle(context, s),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final shares = widget.state.shares;
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    final hasOnlineServer = servers.any((sv) => sv.connected);
    final unpublishedShares = shares.where(_isUnpublished).toList();
    final attentionCount = shares.where(_needsAttention).length;
    final showIOSBanner = widget.state.platform.isIOS && widget.state.hasActiveFileSharing;

    final visibleShares = shares.where((s) {
      if (_filter == 'unpublished') return _isUnpublished(s);
      if (_filter == 'error') return _needsAttention(s);
      if (_filter == 'e2ee') return s.e2eeEnabled;
      return true;
    }).toList();

    return Padding(
      padding: const EdgeInsets.fromLTRB(24, 22, 24, 20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          PageHeader(
            title: '我的分享',
            subtitle: '管理本机已发布的分享条目、多服务端链接与源文件状态',
            trailing: shares.isNotEmpty
                ? Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: [
                      ChoiceChip(
                        label: Text('全部 (${shares.length})'),
                        selected: _filter == 'all',
                        showCheckmark: false,
                        onSelected: (_) => setState(() => _filter = 'all'),
                      ),
                      ChoiceChip(
                        label: const Text('E2EE 加密'),
                        selected: _filter == 'e2ee',
                        showCheckmark: false,
                        onSelected: (_) => setState(() => _filter = 'e2ee'),
                      ),
                      if (unpublishedShares.isNotEmpty)
                        ChoiceChip(
                          label: Text('未发布 (${unpublishedShares.length})'),
                          selected: _filter == 'unpublished',
                          showCheckmark: false,
                          onSelected: (_) => setState(() => _filter = 'unpublished'),
                        ),
                      if (attentionCount > 0)
                        ChoiceChip(
                          label: Text('需处理 ($attentionCount)'),
                          selected: _filter == 'error',
                          showCheckmark: false,
                          onSelected: (_) => setState(() => _filter = 'error'),
                        ),
                    ],
                  )
                : null,
          ),

          if (unpublishedShares.isNotEmpty)
            Container(
              key: const Key('banner_unpublished_shares'),
              width: double.infinity,
              margin: const EdgeInsets.only(bottom: 14),
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
              decoration: BoxDecoration(
                color: c.warningSoft,
                border: Border.all(color: c.warning.withValues(alpha: 0.45)),
                borderRadius: BorderRadius.circular(12),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Icon(Icons.cloud_off_rounded, color: c.warningText, size: 20),
                      const SizedBox(width: 10),
                      Expanded(
                        child: Text(
                          hasOnlineServer
                              ? '有 ${unpublishedShares.length} 条本地分享暂无有效服务端链接（原服务端或域可能已移除），可一键重新发布到当前服务端。'
                              : '有 ${unpublishedShares.length} 条本地分享暂无有效服务端链接，请先在「域与发现」添加并连接服务端后再重新发布。',
                          style: textTheme.bodySmall?.copyWith(color: c.warningText),
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  Wrap(
                    spacing: 8,
                    runSpacing: 8,
                    children: [
                      FilledButton.tonalIcon(
                        key: const Key('btn_batch_republish'),
                        onPressed: hasOnlineServer ? () => _republishBatch(context, unpublishedShares) : null,
                        icon: const Icon(Icons.cloud_upload_outlined, size: 17),
                        label: const Text('批量重新发布'),
                      ),
                      TextButton.icon(
                        key: const Key('btn_cleanup_unpublished'),
                        style: TextButton.styleFrom(foregroundColor: c.dangerText),
                        onPressed: () => _confirmCleanupUnpublished(context, unpublishedShares),
                        icon: const Icon(Icons.cleaning_services_outlined, size: 16),
                        label: const Text('清理失效记录'),
                      ),
                    ],
                  ),
                ],
              ),
            ),

          if (showIOSBanner)
            Container(
              width: double.infinity,
              margin: const EdgeInsets.only(bottom: 14),
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
              decoration: BoxDecoration(
                color: c.warningSoft,
                border: Border.all(color: c.warning.withValues(alpha: 0.45)),
                borderRadius: BorderRadius.circular(12),
              ),
              child: Row(
                children: [
                  Icon(Icons.warning_amber_rounded, color: c.warningText, size: 20),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(
                      'iOS 切入后台约 30 秒会挂起网络，文件分享期间请保持应用在前台运行（文本暂存不受影响）。',
                      style: textTheme.bodySmall?.copyWith(color: c.warningText),
                    ),
                  ),
                  Switch(
                    value: widget.state.wakelockEnabled,
                    onChanged: (v) => widget.state.toggleWakelock(v),
                  ),
                  Text('常亮', style: textTheme.labelSmall?.copyWith(color: c.warningText)),
                ],
              ),
            ),

          Expanded(
            child: visibleShares.isEmpty
                ? EmptyStateView(
                    icon: Icons.folder_shared_outlined,
                    title: shares.isEmpty ? '还没有本地分享记录' : '没有符合条件的分享',
                    description: shares.isEmpty
                        ? '支持直接按路径引用文件或文件夹，不重复拷贝磁盘空间；纯文本支持服务端离线暂存。'
                        : '可切换上方筛选条件查看全部本地分享条目。',
                    action: shares.isEmpty && widget.onPublish != null
                        ? FilledButton.icon(
                            onPressed: widget.onPublish,
                            icon: const Icon(Icons.add_rounded, size: 18),
                            label: const Text('发布新分享'),
                          )
                        : null,
                  )
                : ListView.separated(
                    itemCount: visibleShares.length,
                    separatorBuilder: (_, _) => const SizedBox(height: 10),
                    itemBuilder: (ctx, i) {
                      final s = visibleShares[i];
                      final iosStale = widget.state.iosStaleShareIds.contains(s.shareId);
                      final isSourceErr = _isSourceError(s);
                      final isUnpublished = _isUnpublished(s);
                      final expLabel = _expiryText(s.expiresAt);
                      final isExpired = expLabel == '已过期';
                      final uniqueUrlCount = _buildGroupedShareURLs(s).length;

                      return SectionCard(
                        padding: const EdgeInsets.all(16),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Row(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                FileKindBadge(kind: s.kind, isError: isSourceErr, size: 42),
                                const SizedBox(width: 14),
                                Expanded(
                                  child: Column(
                                    crossAxisAlignment: CrossAxisAlignment.start,
                                    children: [
                                      Wrap(
                                        spacing: 7,
                                        runSpacing: 5,
                                        crossAxisAlignment: WrapCrossAlignment.center,
                                        children: [
                                          Text(s.title, style: textTheme.titleMedium),
                                          StatusPill(
                                            label: visibilityLabel(s.visibilityMode),
                                            tone: PillTone.neutral,
                                          ),
                                          if (isUnpublished)
                                            const StatusPill(
                                              label: '未发布',
                                              tone: PillTone.warning,
                                              icon: Icons.cloud_off_outlined,
                                            ),
                                          if (s.e2eeEnabled)
                                            const StatusPill(
                                              label: 'E2EE',
                                              tone: PillTone.e2ee,
                                              icon: Icons.lock_outline_rounded,
                                            ),
                                          if (s.publicProfileVisible)
                                            const StatusPill(label: '主页公开', tone: PillTone.info),
                                          if (s.status == 'source_missing')
                                            const StatusPill(label: '源文件缺失', tone: PillTone.danger),
                                          if (s.status == 'source_modified')
                                            const StatusPill(label: '源文件已变更', tone: PillTone.danger),
                                          if (iosStale)
                                            const StatusPill(label: '授权书签已失效', tone: PillTone.warning),
                                        ],
                                      ),
                                      const SizedBox(height: 6),
                                      Wrap(
                                        spacing: 12,
                                        runSpacing: 4,
                                        children: [
                                          Text(
                                            formatBytes(s.totalSize),
                                            style: AppTypography.tabular(
                                              textTheme.bodySmall!.copyWith(color: c.textSecondary),
                                            ),
                                          ),
                                          Text(
                                            expLabel,
                                            style: textTheme.bodySmall?.copyWith(
                                              color: isExpired ? c.dangerText : c.textSecondary,
                                            ),
                                          ),
                                          Text(
                                            isUnpublished ? '无有效链接' : 'URL 数：$uniqueUrlCount',
                                            style: AppTypography.tabular(
                                              textTheme.bodySmall!.copyWith(
                                                color: isUnpublished ? c.warningText : c.textSecondary,
                                              ),
                                            ),
                                          ),
                                        ],
                                      ),
                                    ],
                                  ),
                                ),
                              ],
                            ),
                            const SizedBox(height: 12),
                            Divider(color: c.border),
                            const SizedBox(height: 10),
                            Wrap(
                              spacing: 8,
                              runSpacing: 8,
                              crossAxisAlignment: WrapCrossAlignment.center,
                              children: [
                                if (isUnpublished)
                                  FilledButton.icon(
                                    onPressed: () => _republishSingle(context, s),
                                    icon: const Icon(Icons.publish_rounded, size: 17),
                                    label: const Text('重新发布'),
                                  )
                                else
                                  FilledButton.tonalIcon(
                                    onPressed: () => _showURLs(context, s),
                                    icon: const Icon(Icons.link_rounded, size: 17),
                                    label: const Text('链接与二维码'),
                                  ),
                                if (isSourceErr)
                                  FilledButton.icon(
                                    style: FilledButton.styleFrom(backgroundColor: c.warning),
                                    onPressed: () => _rebindSource(context, s),
                                    icon: const Icon(Icons.folder_open_rounded, size: 17),
                                    label: const Text('重选源文件'),
                                  ),
                                OutlinedButton.icon(
                                  onPressed: () => _editShare(context, s),
                                  icon: const Icon(Icons.edit_outlined, size: 16),
                                  label: const Text('编辑属性'),
                                ),
                                if (!isUnpublished)
                                  OutlinedButton.icon(
                                    onPressed: () => _renew(context, s),
                                    icon: const Icon(Icons.update_rounded, size: 16),
                                    label: const Text('续期'),
                                  ),
                                TextButton.icon(
                                  style: TextButton.styleFrom(foregroundColor: c.dangerText),
                                  onPressed: () => _confirmDelete(context, s),
                                  icon: const Icon(Icons.delete_outline_rounded, size: 17),
                                  label: const Text('删除'),
                                ),
                              ],
                            ),
                          ],
                        ),
                      );
                    },
                  ),
          ),
        ],
      ),
    );
  }
}
