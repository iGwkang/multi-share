import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';

import '../models/models.dart';
import '../state/app_state.dart';
import '../theme/app_theme.dart';
import '../widgets/publish_dialog.dart';
import '../widgets/ui_kit.dart';

/// 我的分享页：展示个人全部分享、可见范围、过期一键续期、源文件缺失/变更重绑与多服务端 URL 汇总。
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

  bool _isShareError(LocalShare s) {
    final iosStale = widget.state.iosStaleShareIds.contains(s.shareId);
    return s.status == 'source_missing' || s.status == 'source_modified' || iosStale;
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
        content: Text('确定删除「${s.title}」吗？删除后原分享链接将立即失效，但不会删除本机原始文件。'),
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

  Future<void> _editShare(BuildContext context, LocalShare s) async {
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

    final saved = await showDialog<bool>(
      context: context,
      builder: (dctx) => StatefulBuilder(
        builder: (dctx, setLocal) => AlertDialog(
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
                    decoration: const InputDecoration(labelText: '可见范围'),
                    items: const [
                      DropdownMenuItem(value: 'all_domains', child: Text('全部已加入域')),
                      DropdownMenuItem(value: 'selected_domains', child: Text('指定 (服务端, 域名)')),
                      DropdownMenuItem(value: 'link_only', child: Text('仅链接可见（单独分享）')),
                    ],
                    onChanged: (v) => setLocal(() {
                      vis = v ?? vis;
                      if (vis == 'link_only') {
                        pubProfile = false;
                        reqDomainAuth = false;
                      }
                    }),
                  ),
                  if (vis == 'selected_domains' && widget.state.domains.isNotEmpty) ...[
                    const SizedBox(height: 10),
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
                ],
              ),
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
            FilledButton(onPressed: () => Navigator.of(dctx).pop(true), child: const Text('保存更新')),
          ],
        ),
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
    final urls = s.targets
        .map((t) => ShareURL(
              serverId: t.serverId,
              serverName: t.domainName.isEmpty ? t.serverId : '${t.serverId}/${t.domainName}',
              shareToken: t.shareToken,
              shareBaseUrl: t.shareBaseUrl,
              shareUrl: t.shareUrl,
            ))
        .toList();
    showDialog<void>(
      context: context,
      builder: (_) => UrlSummaryDialog(title: s.title, urls: urls),
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final shares = widget.state.shares;
    final errCount = shares.where(_isShareError).length;
    final showIOSBanner = widget.state.platform.isIOS && widget.state.hasActiveFileSharing;

    final visibleShares = shares.where((s) {
      if (_filter == 'error') return _isShareError(s);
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
                      if (errCount > 0)
                        ChoiceChip(
                          label: Text('需处理 ($errCount)'),
                          selected: _filter == 'error',
                          showCheckmark: false,
                          onSelected: (_) => setState(() => _filter = 'error'),
                        ),
                    ],
                  )
                : null,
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
                      final isErr = _isShareError(s);
                      final expLabel = _expiryText(s.expiresAt);
                      final isExpired = expLabel == '已过期';

                      return SectionCard(
                        padding: const EdgeInsets.all(16),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Row(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                FileKindBadge(kind: s.kind, isError: isErr, size: 42),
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
                                            'URL 数：${s.targets.length}',
                                            style: AppTypography.tabular(
                                              textTheme.bodySmall!.copyWith(color: c.textSecondary),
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
                                FilledButton.tonalIcon(
                                  onPressed: () => _showURLs(context, s),
                                  icon: const Icon(Icons.link_rounded, size: 17),
                                  label: const Text('链接与二维码'),
                                ),
                                if (isErr)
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
