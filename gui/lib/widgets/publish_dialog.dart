import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../models/models.dart';
import '../theme/app_theme.dart';
import 'ui_kit.dart';

/// 发布分享弹窗：完整实现过期预设、可见范围、无密码域 E2EE 禁选与个人主页互斥校验。
class PublishDialog extends StatefulWidget {
  final List<ServerStatus> servers;
  final List<DomainView> domains;
  final Future<PublishResult> Function(PublishOptions opts) onPublish;
  final String? initialText;
  final List<String>? initialPaths;

  const PublishDialog({
    super.key,
    required this.servers,
    required this.domains,
    required this.onPublish,
    this.initialText,
    this.initialPaths,
  });

  @override
  State<PublishDialog> createState() => _PublishDialogState();
}

class _PublishDialogState extends State<PublishDialog> {
  String _kind = 'file';
  List<String> _paths = [];
  bool _pathsAreFolder = false;
  final _textCtrl = TextEditingController();
  final _titleCtrl = TextEditingController();
  final _passcodeCtrl = TextEditingController();
  final _maxDlCtrl = TextEditingController();

  String _ttlPreset = '7d';
  String _visibilityMode = 'all_domains';
  final Set<String> _selectedDomainKeys = {}; // "serverId::domainName"
  final Set<String> _selectedServerIds = {};

  bool _e2ee = false;
  bool _requireDomainAuth = false;
  String _authDomainName = '';
  bool _publicProfile = false;
  bool _submitting = false;
  String? _errorText;

  @override
  void initState() {
    super.initState();
    for (final s in widget.servers) {
      _selectedServerIds.add(s.serverId);
    }
    if (widget.initialText != null && widget.initialText!.isNotEmpty) {
      _kind = 'text';
      _textCtrl.text = widget.initialText!;
    } else if (widget.initialPaths != null && widget.initialPaths!.isNotEmpty) {
      _paths = List.of(widget.initialPaths!);
      _pathsAreFolder = false;
      _kind = _paths.length > 1 ? 'multi_file' : 'file';
    }
  }

  @override
  void dispose() {
    _textCtrl.dispose();
    _titleCtrl.dispose();
    _passcodeCtrl.dispose();
    _maxDlCtrl.dispose();
    super.dispose();
  }

  List<DomainView> get _effectiveDomains {
    if (_visibilityMode == 'link_only') return const [];
    if (_visibilityMode == 'all_domains') return widget.domains;
    return widget.domains
        .where((d) => _selectedDomainKeys.contains('${d.serverId}::${d.domainName}'))
        .toList();
  }

  bool get _hasPasswordlessDomain =>
      _visibilityMode != 'link_only' && _effectiveDomains.any((d) => !d.hasPassword);

  bool get _hasPasswordDomain =>
      _visibilityMode != 'link_only' && _effectiveDomains.any((d) => d.hasPassword);

  bool get _e2eeDisabledByDomain => _visibilityMode != 'link_only' && _hasPasswordlessDomain;

  bool get _publicProfileBlocked =>
      _visibilityMode == 'link_only' || _e2ee || _requireDomainAuth || _hasPasswordDomain;

  List<String> get _passwordDomainNames =>
      _effectiveDomains.where((d) => d.hasPassword).map((d) => d.domainName).toSet().toList();

  Future<void> _pickFiles() async {
    final files = await FilePicker.pickFiles(
      dialogTitle: '选择要分享的文件（支持多选）',
    );
    if (files.isEmpty) return;
    final paths = files.map((f) => f.path).whereType<String>().toList();
    if (paths.isEmpty) return;
    setState(() {
      _paths = paths;
      _pathsAreFolder = false;
      _kind = paths.length > 1 ? 'multi_file' : 'file';
    });
  }

  Future<void> _pickFolder() async {
    // ignore: deprecated_member_use
    final dir = await FilePicker.getDirectoryPath(dialogTitle: '选择要分享的文件夹');
    if (dir == null || dir.isEmpty) return;
    setState(() {
      _paths = [dir];
      _pathsAreFolder = true;
      _kind = 'folder';
    });
  }

  Future<void> _pasteClipboard() async {
    final data = await Clipboard.getData(Clipboard.kTextPlain);
    if (data?.text != null && data!.text!.isNotEmpty) {
      setState(() {
        _kind = 'text';
        _textCtrl.text = data.text!;
      });
    }
  }

  void _syncMutexFlags() {
    if (_e2eeDisabledByDomain && _e2ee) {
      _e2ee = false;
    }
    if (_publicProfileBlocked && _publicProfile) {
      _publicProfile = false;
    }
    if (_visibilityMode == 'link_only' && _requireDomainAuth) {
      _requireDomainAuth = false;
      _authDomainName = '';
    }
    if (_authDomainName.isNotEmpty && !_passwordDomainNames.contains(_authDomainName)) {
      _authDomainName = '';
    }
  }

  Future<void> _submit() async {
    if (_kind == 'text' && _textCtrl.text.isEmpty) {
      setState(() => _errorText = '请输入要分享的文本内容');
      return;
    }
    if (_kind != 'text' && _paths.isEmpty) {
      setState(() => _errorText = '请先选择文件或文件夹');
      return;
    }
    if (_visibilityMode == 'selected_domains' && _selectedDomainKeys.isEmpty) {
      setState(() => _errorText = '请至少勾选一个目标域');
      return;
    }
    final maxDlRaw = _maxDlCtrl.text.trim();
    int? maxDl;
    if (maxDlRaw.isNotEmpty) {
      maxDl = int.tryParse(maxDlRaw);
      if (maxDl == null || maxDl <= 0) {
        setState(() => _errorText = '最大下载次数必须为正整数');
        return;
      }
    }

    setState(() {
      _submitting = true;
      _errorText = null;
    });
    try {
      final opts = PublishOptions(
        kind: _kind,
        paths: _paths,
        text: _textCtrl.text,
        title: _titleCtrl.text.trim(),
        ttlPreset: _ttlPreset,
        visibilityMode: _visibilityMode,
        domains: _visibilityMode == 'selected_domains' ? _selectedDomainKeys.toList() : const [],
        serverIds: _visibilityMode == 'link_only' ? _selectedServerIds.toList() : const [],
        e2ee: _e2ee,
        passcode: _passcodeCtrl.text.trim(),
        requireDomainAuth: _requireDomainAuth,
        authDomainName: _requireDomainAuth ? _authDomainName : '',
        maxDownloads: maxDl,
        publicProfileVisible: _publicProfile,
      );
      final res = await widget.onPublish(opts);
      if (!mounted) return;
      Navigator.of(context).pop(res);
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorText = e.toString());
    } finally {
      if (mounted) {
        setState(() => _submitting = false);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;

    return AlertDialog(
      titlePadding: const EdgeInsets.fromLTRB(22, 20, 14, 12),
      contentPadding: const EdgeInsets.fromLTRB(22, 4, 22, 16),
      actionsPadding: const EdgeInsets.fromLTRB(22, 0, 22, 18),
      title: Row(
        children: [
          Container(
            width: 34,
            height: 34,
            decoration: BoxDecoration(
              color: c.accent.withValues(alpha: 0.14),
              borderRadius: BorderRadius.circular(9),
            ),
            child: Icon(Icons.upload_file_rounded, size: 19, color: c.accent),
          ),
          const SizedBox(width: 10),
          const Expanded(child: Text('发布分享')),
          IconButton(
            tooltip: '关闭',
            visualDensity: VisualDensity.compact,
            onPressed: _submitting ? null : () => Navigator.of(context).pop(),
            icon: const Icon(Icons.close_rounded, size: 19),
          ),
        ],
      ),
      content: SizedBox(
        width: 580,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              SizedBox(
                width: double.infinity,
                child: SegmentedButton<String>(
                  showSelectedIcon: false,
                  segments: const [
                    ButtonSegment(value: 'file', icon: Icon(Icons.insert_drive_file_outlined, size: 16), label: Text('文件')),
                    ButtonSegment(value: 'folder', icon: Icon(Icons.folder_outlined, size: 16), label: Text('文件夹')),
                    ButtonSegment(value: 'text', icon: Icon(Icons.notes_rounded, size: 16), label: Text('纯文本')),
                  ],
                  selected: {_kind == 'multi_file' ? 'file' : _kind},
                  onSelectionChanged: (s) {
                    final next = s.first;
                    setState(() {
                      if (next == 'folder') {
                        if (!_pathsAreFolder) _paths = [];
                        _kind = 'folder';
                      } else if (next == 'file') {
                        if (_pathsAreFolder) _paths = [];
                        _kind = _paths.length > 1 ? 'multi_file' : 'file';
                      } else {
                        _kind = next;
                      }
                    });
                  },
                ),
              ),
              const SizedBox(height: 14),
              if (_kind == 'text') ...[
                TextField(
                  controller: _textCtrl,
                  maxLines: 5,
                  style: AppTypography.mono(context, fontSize: 13),
                  decoration: InputDecoration(
                    labelText: '文本内容（服务端默认可暂存 ≤ 1 MiB）',
                    alignLabelWithHint: true,
                    suffixIcon: IconButton(
                      tooltip: '从剪贴板粘贴',
                      onPressed: _pasteClipboard,
                      icon: const Icon(Icons.content_paste_rounded, size: 18),
                    ),
                  ),
                ),
              ] else ...[
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(14),
                  decoration: BoxDecoration(
                    color: c.surfaceRecessed,
                    borderRadius: BorderRadius.circular(12),
                    border: Border.all(color: c.borderStrong),
                  ),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Wrap(
                        spacing: 8,
                        runSpacing: 8,
                        children: [
                          if (_kind == 'folder')
                            FilledButton.tonalIcon(
                              onPressed: _pickFolder,
                              icon: const Icon(Icons.folder_open_rounded, size: 17),
                              label: const Text('选择文件夹'),
                            )
                          else
                            FilledButton.tonalIcon(
                              onPressed: _pickFiles,
                              icon: const Icon(Icons.attach_file_rounded, size: 17),
                              label: const Text('选择文件'),
                            ),
                          if (_paths.isNotEmpty)
                            TextButton(
                              onPressed: () => setState(() => _paths = []),
                              child: const Text('清空已选'),
                            ),
                        ],
                      ),
                      const SizedBox(height: 10),
                      if (_paths.isEmpty)
                        Text(
                          _kind == 'folder'
                              ? '尚未选择文件夹（桌面端按原路径直接引用，不重复拷贝磁盘空间）'
                              : '尚未选择文件（桌面端按原路径直接引用，不重复拷贝磁盘空间）',
                          style: textTheme.bodySmall?.copyWith(color: c.textMuted),
                        )
                      else
                        Container(
                          width: double.infinity,
                          padding: const EdgeInsets.all(10),
                          decoration: BoxDecoration(
                            color: c.surface,
                            borderRadius: BorderRadius.circular(8),
                            border: Border.all(color: c.border),
                          ),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              StatusPill(
                                label: _kind == 'folder' ? '已选文件夹' : '已选 ${_paths.length} 个文件',
                                tone: PillTone.info,
                              ),
                              const SizedBox(height: 6),
                              Text(
                                _paths.join('\n'),
                                style: AppTypography.mono(context, fontSize: 12, color: c.textSecondary),
                                maxLines: 4,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                    ],
                  ),
                ),
              ],
              const SizedBox(height: 14),
              TextField(
                controller: _titleCtrl,
                decoration: const InputDecoration(
                  labelText: '标题（可选，默认取文件名）',
                ),
              ),
              const SizedBox(height: 12),
              Row(
                children: [
                  Expanded(
                    child: DropdownButtonFormField<String>(
                      initialValue: _ttlPreset,
                      isExpanded: true,
                      decoration: const InputDecoration(labelText: '过期时间'),
                      items: const [
                        DropdownMenuItem(
                          value: '1d',
                          child: Text('1 天', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: '3d',
                          child: Text('3 天', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: '7d',
                          child: Text('7 天', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: '30d',
                          child: Text('30 天', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                        DropdownMenuItem(
                          value: 'never',
                          child: Text('永不过期', maxLines: 1, overflow: TextOverflow.ellipsis),
                        ),
                      ],
                      onChanged: (v) => setState(() => _ttlPreset = v ?? '7d'),
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    flex: 2,
                    child: DropdownButtonFormField<String>(
                      initialValue: _visibilityMode,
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
                      onChanged: (v) {
                        setState(() {
                          _visibilityMode = v ?? 'all_domains';
                          _syncMutexFlags();
                        });
                      },
                    ),
                  ),
                ],
              ),
              if (_visibilityMode == 'selected_domains') ...[
                const SizedBox(height: 10),
                if (widget.domains.isEmpty)
                  Text('尚未加入任何域', style: textTheme.bodySmall?.copyWith(color: c.warningText))
                else
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: widget.domains.map((d) {
                      final key = '${d.serverId}::${d.domainName}';
                      final selected = _selectedDomainKeys.contains(key);
                      final disabledByPublic = _publicProfile && d.hasPassword;
                      return FilterChip(
                        avatar: d.hasPassword ? const Icon(Icons.lock_outline_rounded, size: 15) : null,
                        label: Text('${d.serverName}/${d.domainName}'),
                        selected: selected,
                        onSelected: disabledByPublic
                            ? null
                            : (on) {
                                setState(() {
                                  if (on) {
                                    _selectedDomainKeys.add(key);
                                  } else {
                                    _selectedDomainKeys.remove(key);
                                  }
                                  _syncMutexFlags();
                                });
                              },
                      );
                    }).toList(),
                  ),
              ],
              if (_visibilityMode == 'link_only' && widget.servers.isNotEmpty) ...[
                const SizedBox(height: 10),
                Text('生成 URL 的目标服务端：', style: textTheme.labelMedium),
                const SizedBox(height: 6),
                Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: widget.servers.map((s) {
                    return FilterChip(
                      label: Text(s.name),
                      selected: _selectedServerIds.contains(s.serverId),
                      onSelected: (on) {
                        setState(() {
                          if (on) {
                            _selectedServerIds.add(s.serverId);
                          } else {
                            _selectedServerIds.remove(s.serverId);
                          }
                        });
                      },
                    );
                  }).toList(),
                ),
              ],
              const SizedBox(height: 16),
              Material(
                color: c.surfaceRecessed,
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.circular(12),
                  side: BorderSide(color: c.border),
                ),
                clipBehavior: Clip.antiAlias,
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(14, 6, 10, 12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      SwitchListTile(
                        contentPadding: EdgeInsets.zero,
                        key: const Key('switch_e2ee'),
                        title: Text('严格端到端加密（E2EE）', style: textTheme.titleSmall),
                        subtitle: _e2eeDisabledByDomain
                            ? Text(
                                '无密码域不支持域内 E2EE，请切换为「仅链接可见」以启用 #k= 加密',
                                style: textTheme.labelSmall?.copyWith(color: c.warningText),
                              )
                            : Text(
                                '密文封包传输，服务端不可见内容与明文标题',
                                style: textTheme.labelSmall?.copyWith(color: c.textSecondary),
                              ),
                        value: _e2ee,
                        onChanged: (_e2eeDisabledByDomain || _publicProfile)
                            ? null
                            : (v) {
                                setState(() {
                                  _e2ee = v;
                                  _syncMutexFlags();
                                });
                              },
                      ),
                      Divider(color: c.border),
                      SwitchListTile(
                        contentPadding: EdgeInsets.zero,
                        key: const Key('switch_public_profile'),
                        title: Text('显示在个人分享主页', style: textTheme.titleSmall),
                        subtitle: _publicProfileBlocked
                            ? Text(
                                '仅公开、未加密、非单独分享且未绑定有密码域的条目可展示在个人主页',
                                style: textTheme.labelSmall?.copyWith(color: c.textMuted),
                              )
                            : Text(
                                '该分享将在个人主页对任何拿到主页链接的人公开可见',
                                style: textTheme.labelSmall?.copyWith(color: c.warningText),
                              ),
                        value: _publicProfile,
                        onChanged: _publicProfileBlocked
                            ? null
                            : (v) {
                                setState(() {
                                  _publicProfile = v;
                                  _syncMutexFlags();
                                });
                              },
                      ),
                      Divider(color: c.border),
                      SwitchListTile(
                        contentPadding: EdgeInsets.zero,
                        key: const Key('switch_domain_auth'),
                        title: Text('打开链接时要求校验所属域密码', style: textTheme.titleSmall),
                        value: _requireDomainAuth,
                        onChanged: (_visibilityMode == 'link_only' || _publicProfile || !_hasPasswordDomain)
                            ? null
                            : (v) {
                                setState(() {
                                  _requireDomainAuth = v;
                                  _syncMutexFlags();
                                });
                              },
                      ),
                      if (_requireDomainAuth && _passwordDomainNames.isNotEmpty) ...[
                        const SizedBox(height: 6),
                        DropdownButtonFormField<String>(
                          initialValue: _authDomainName,
                          isExpanded: true,
                          decoration: const InputDecoration(labelText: '限定校验域（可选）'),
                          items: [
                            const DropdownMenuItem(
                              value: '',
                              child: Text('任一已绑定加密域均可', maxLines: 1, overflow: TextOverflow.ellipsis),
                            ),
                            for (final dn in _passwordDomainNames)
                              DropdownMenuItem(
                                value: dn,
                                child: Text('仅限域：$dn', maxLines: 1, overflow: TextOverflow.ellipsis),
                              ),
                          ],
                          onChanged: (v) => setState(() => _authDomainName = v ?? ''),
                        ),
                      ],
                    ],
                  ),
                ),
              ),
              const SizedBox(height: 12),
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _passcodeCtrl,
                      decoration: const InputDecoration(
                        labelText: '提取码（可选）',
                      ),
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: TextField(
                      controller: _maxDlCtrl,
                      keyboardType: TextInputType.number,
                      decoration: const InputDecoration(
                        labelText: '最大下载次数（1=阅后即焚）',
                      ),
                    ),
                  ),
                ],
              ),
              if (_errorText != null) ...[
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                  decoration: BoxDecoration(
                    color: c.dangerSoft,
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: c.danger.withValues(alpha: 0.35)),
                  ),
                  child: Text(_errorText!, style: textTheme.bodySmall?.copyWith(color: c.dangerText)),
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: _submitting ? null : () => Navigator.of(context).pop(),
          child: const Text('取消'),
        ),
        FilledButton.icon(
          onPressed: _submitting ? null : _submit,
          icon: _submitting
              ? const SizedBox(
                  width: 15,
                  height: 15,
                  child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                )
              : const Icon(Icons.check_rounded, size: 18),
          label: Text(_submitting ? '发布中…' : '发布并生成链接'),
        ),
      ],
    );
  }
}

/// 发布完成后的多服务端 URL 汇总与二维码预览弹窗。
class UrlSummaryDialog extends StatelessWidget {
  final String title;
  final List<ShareURL> urls;
  final List<String> warnings;
  final VoidCallback? onRepublish;

  const UrlSummaryDialog({
    super.key,
    required this.title,
    required this.urls,
    this.warnings = const [],
    this.onRepublish,
  });

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final allText = urls.map((u) => u.shareUrl).join('\n');
    final isEmpty = urls.isEmpty;

    return AlertDialog(
      title: Row(
        children: [
          Container(
            width: 34,
            height: 34,
            decoration: BoxDecoration(
              color: isEmpty ? c.warningSoft : c.successSoft,
              borderRadius: BorderRadius.circular(9),
            ),
            child: Icon(
              isEmpty ? Icons.link_off_rounded : Icons.check_circle_outline_rounded,
              color: isEmpty ? c.warningText : c.successText,
              size: 20,
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              isEmpty ? '暂无有效分享链接：$title' : '已生成分享链接：$title',
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
      content: SizedBox(
        width: 540,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              if (isEmpty)
                Container(
                  width: double.infinity,
                  margin: const EdgeInsets.only(bottom: 10),
                  padding: const EdgeInsets.all(14),
                  decoration: BoxDecoration(
                    color: c.warningSoft,
                    borderRadius: BorderRadius.circular(12),
                    border: Border.all(color: c.warning.withValues(alpha: 0.4)),
                  ),
                  child: Text(
                    '当前分享未发布到任何有效服务端（原服务端或域可能已被删除）。本地记录与设置均已保留，可重新发布到新的服务端生成链接。',
                    style: textTheme.bodySmall?.copyWith(color: c.warningText),
                  ),
                ),
              for (final u in urls)
                Container(
                  margin: const EdgeInsets.only(bottom: 10),
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: c.surfaceRecessed,
                    borderRadius: BorderRadius.circular(12),
                    border: Border.all(color: c.border),
                  ),
                  child: Row(
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(u.serverName, style: textTheme.titleSmall),
                            const SizedBox(height: 4),
                            SelectableText(
                              u.shareUrl,
                              style: AppTypography.mono(context, fontSize: 12, color: c.textSecondary),
                            ),
                          ],
                        ),
                      ),
                      const SizedBox(width: 8),
                      IconButton(
                        tooltip: '复制链接',
                        icon: const Icon(Icons.copy_rounded, size: 18),
                        onPressed: () {
                          Clipboard.setData(ClipboardData(text: u.shareUrl));
                          ScaffoldMessenger.of(context).showSnackBar(
                            const SnackBar(content: Text('已复制链接')),
                          );
                        },
                      ),
                      IconButton(
                        tooltip: '查看二维码',
                        icon: const Icon(Icons.qr_code_rounded, size: 19),
                        onPressed: () {
                          showDialog<void>(
                            context: context,
                            builder: (_) => AlertDialog(
                              title: Text('${u.serverName} 二维码'),
                              content: Column(
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  Container(
                                    padding: const EdgeInsets.all(12),
                                    decoration: BoxDecoration(
                                      color: Colors.white,
                                      borderRadius: BorderRadius.circular(12),
                                    ),
                                    child: SizedBox(
                                      width: 220,
                                      height: 220,
                                      child: QrImageView(
                                        data: u.shareUrl,
                                        backgroundColor: Colors.white,
                                      ),
                                    ),
                                  ),
                                ],
                              ),
                              actions: [
                                TextButton(
                                  onPressed: () => Navigator.of(context).pop(),
                                  child: const Text('关闭'),
                                ),
                              ],
                            ),
                          );
                        },
                      ),
                    ],
                  ),
                ),
              for (final w in warnings)
                Container(
                  width: double.infinity,
                  margin: const EdgeInsets.only(top: 6),
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                  decoration: BoxDecoration(
                    color: c.warningSoft,
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: c.warning.withValues(alpha: 0.35)),
                  ),
                  child: Text('提示：$w', style: textTheme.bodySmall?.copyWith(color: c.warningText)),
                ),
            ],
          ),
        ),
      ),
      actions: [
        if (isEmpty && onRepublish != null)
          FilledButton.icon(
            onPressed: () {
              Navigator.of(context).pop();
              onRepublish!();
            },
            icon: const Icon(Icons.publish_rounded, size: 18),
            label: const Text('重新发布'),
          ),
        if (urls.isNotEmpty)
          OutlinedButton.icon(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: allText));
              ScaffoldMessenger.of(context).showSnackBar(
                const SnackBar(content: Text('已复制全部链接')),
              );
            },
            icon: const Icon(Icons.copy_all_rounded, size: 18),
            label: const Text('复制全部链接'),
          ),
        FilledButton(
          onPressed: () => Navigator.of(context).pop(),
          child: Text(isEmpty ? '关闭' : '完成'),
        ),
      ],
    );
  }
}
