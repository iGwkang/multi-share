import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';

import '../models/models.dart';
import '../state/app_state.dart';
import '../widgets/publish_dialog.dart';

/// 我的分享页：展示个人全部分享、可见范围、过期一键续期、源文件缺失/变更重绑与多服务端 URL 汇总。
class MySharesScreen extends StatelessWidget {
  final AppState state;

  const MySharesScreen({super.key, required this.state});

  String _expiryText(int? expiresAt) {
    if (expiresAt == null) return '永不过期';
    final dt = DateTime.fromMillisecondsSinceEpoch(expiresAt);
    final diff = dt.difference(DateTime.now());
    if (diff.isNegative) return '已过期';
    if (diff.inDays > 0) return '剩余 ${diff.inDays} 天';
    if (diff.inHours > 0) return '剩余 ${diff.inHours} 小时';
    return '即将过期';
  }

  Future<void> _renew(BuildContext context, LocalShare s) async {
    final ttl = await showDialog<String>(
      context: context,
      builder: (ctx) => SimpleDialog(
        title: const Text('选择续期时长'),
        children: [
          for (final entry in const [
            ('1d', '1 天'),
            ('3d', '3 天'),
            ('7d', '7 天'),
            ('30d', '30 天'),
            ('never', '永不过期'),
          ])
            SimpleDialogOption(
              onPressed: () => Navigator.of(ctx).pop(entry.$1),
              child: Text(entry.$2),
            ),
        ],
      ),
    );
    if (ttl == null) return;
    try {
      final res = await state.api?.renewShare(shareId: s.shareId, ttlPreset: ttl);
      await state.refreshAll();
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
      await state.api?.rebindShareSource(s.shareId, paths);
      if (state.platform.isIOS) {
        await state.persistIOSBookmarksForShare(s.shareId, paths);
      }
      await state.refreshAll();
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('已重新绑定源文件并同步')));
    } catch (e) {
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('重绑失败：$e')));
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
          title: const Text('编辑分享属性'),
          content: SizedBox(
            width: 460,
            child: SingleChildScrollView(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  TextField(
                    controller: titleCtrl,
                    decoration: const InputDecoration(labelText: '分享标题', border: OutlineInputBorder(), isDense: true),
                  ),
                  const SizedBox(height: 10),
                  DropdownButtonFormField<String>(
                    initialValue: vis,
                    decoration: const InputDecoration(labelText: '可见范围', border: OutlineInputBorder(), isDense: true),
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
                  if (vis == 'selected_domains' && state.domains.isNotEmpty) ...[
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 6,
                      children: state.domains.map((d) {
                        final key = '${d.serverId}::${d.domainName}';
                        return FilterChip(
                          label: Text('${d.serverName}/${d.domainName}${d.hasPassword ? ' 🔒' : ''}'),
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
                  const SizedBox(height: 10),
                  TextField(
                    controller: passCtrl,
                    decoration: InputDecoration(
                      labelText: s.hasPasscode ? '新提取码（留空保持不变）' : '设置提取码（可选）',
                      border: const OutlineInputBorder(),
                      isDense: true,
                    ),
                  ),
                  if (s.hasPasscode)
                    CheckboxListTile(
                      contentPadding: EdgeInsets.zero,
                      value: clearPasscode,
                      onChanged: (v) => setLocal(() => clearPasscode = v ?? false),
                      title: const Text('清除现有提取码', style: TextStyle(fontSize: 13)),
                    ),
                  const SizedBox(height: 8),
                  TextField(
                    controller: maxDlCtrl,
                    keyboardType: TextInputType.number,
                    decoration: const InputDecoration(
                      labelText: '最大下载次数（留空不限）',
                      border: OutlineInputBorder(),
                      isDense: true,
                    ),
                  ),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: const Text('打开链接时要求校验所属域密码', style: TextStyle(fontSize: 13)),
                    value: reqDomainAuth,
                    onChanged: vis == 'link_only' ? null : (v) => setLocal(() => reqDomainAuth = v),
                  ),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: const Text('显示在个人分享主页', style: TextStyle(fontSize: 13)),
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
        await state.api?.updateShare(UpdateShareOptions(
          shareId: s.shareId,
          title: titleCtrl.text.trim().isEmpty ? s.title : titleCtrl.text.trim(),
          visibilityMode: vis,
          domains: vis == 'selected_domains' ? selectedKeys.toList() : const [],
          passcode: passcodeOpt,
          requireDomainAuth: reqDomainAuth,
          maxDownloads: maxDl,
          publicProfileVisible: pubProfile,
        ));
        await state.refreshAll();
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
    final shares = state.shares;
    final showIOSBanner = state.platform.isIOS && state.hasActiveFileSharing;

    return Padding(
      padding: const EdgeInsets.all(16),
      child: Column(
        children: [
          if (showIOSBanner)
            Container(
              width: double.infinity,
              margin: const EdgeInsets.only(bottom: 12),
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(
                color: Colors.amber.withValues(alpha: 0.14),
                border: Border.all(color: Colors.amber),
                borderRadius: BorderRadius.circular(10),
              ),
              child: Row(
                children: [
                  const Icon(Icons.warning_amber, color: Colors.amber),
                  const SizedBox(width: 10),
                  const Expanded(
                    child: Text('iOS 切入后台约 30 秒会挂起网络，文件分享期间请保持应用在前台运行（文本暂存不受影响）。', style: TextStyle(fontSize: 12)),
                  ),
                  Switch(
                    value: state.wakelockEnabled,
                    onChanged: (v) => state.toggleWakelock(v),
                  ),
                  const Text('常亮', style: TextStyle(fontSize: 12)),
                ],
              ),
            ),
          Expanded(
            child: shares.isEmpty
                ? const Center(child: Text('暂无本地分享记录，点击右上角「发布分享」创建。'))
                : ListView.builder(
                    itemCount: shares.length,
                    itemBuilder: (ctx, i) {
                      final s = shares[i];
                      final iosStale = state.iosStaleShareIds.contains(s.shareId);
                      final isErr = s.status == 'source_missing' || s.status == 'source_modified' || iosStale;
                      return Card(
                        margin: const EdgeInsets.only(bottom: 10),
                        child: ListTile(
                          leading: Icon(
                            s.kind == 'text' ? Icons.notes : (s.kind == 'folder' ? Icons.folder : Icons.insert_drive_file),
                            color: isErr ? Colors.redAccent : null,
                          ),
                          title: Wrap(
                            spacing: 6,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              Text(s.title, style: const TextStyle(fontWeight: FontWeight.w600)),
                              Chip(
                                label: Text(visibilityLabel(s.visibilityMode), style: const TextStyle(fontSize: 10)),
                                visualDensity: VisualDensity.compact,
                              ),
                              if (s.e2eeEnabled)
                                const Chip(label: Text('E2EE', style: TextStyle(fontSize: 10)), visualDensity: VisualDensity.compact),
                              if (s.publicProfileVisible)
                                const Chip(label: Text('主页公开', style: TextStyle(fontSize: 10)), visualDensity: VisualDensity.compact),
                              if (s.status == 'source_missing')
                                const Chip(
                                  backgroundColor: Color(0x33EF4444),
                                  label: Text('源文件缺失', style: TextStyle(fontSize: 10, color: Colors.redAccent)),
                                  visualDensity: VisualDensity.compact,
                                ),
                              if (s.status == 'source_modified')
                                const Chip(
                                  backgroundColor: Color(0x33EF4444),
                                  label: Text('源文件已变更', style: TextStyle(fontSize: 10, color: Colors.redAccent)),
                                  visualDensity: VisualDensity.compact,
                                ),
                              if (iosStale)
                                const Chip(
                                  backgroundColor: Color(0x33F59E0B),
                                  label: Text('授权书签已失效', style: TextStyle(fontSize: 10, color: Colors.amber)),
                                  visualDensity: VisualDensity.compact,
                                ),
                            ],
                          ),
                          subtitle: Text('${formatBytes(s.totalSize)} · ${_expiryText(s.expiresAt)} · URL数：${s.targets.length}'),
                          trailing: Wrap(
                            spacing: 4,
                            children: [
                              if (isErr)
                                TextButton(
                                  onPressed: () => _rebindSource(context, s),
                                  child: const Text('重选文件'),
                                ),
                              IconButton(
                                tooltip: '编辑属性',
                                icon: const Icon(Icons.edit_outlined),
                                onPressed: () => _editShare(context, s),
                              ),
                              IconButton(
                                tooltip: '查看链接与二维码',
                                icon: const Icon(Icons.link),
                                onPressed: () => _showURLs(context, s),
                              ),
                              IconButton(
                                tooltip: '续期',
                                icon: const Icon(Icons.update),
                                onPressed: () => _renew(context, s),
                              ),
                              IconButton(
                                tooltip: '删除',
                                icon: const Icon(Icons.delete_outline),
                                onPressed: () async {
                                  await state.api?.deleteShare(s.shareId);
                                  await state.refreshAll();
                                },
                              ),
                            ],
                          ),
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
