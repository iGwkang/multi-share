import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../models/models.dart';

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
      _kind = paths.length > 1 ? 'multi_file' : 'file';
    });
  }

  Future<void> _pickFolder() async {
    // ignore: deprecated_member_use
    final dir = await FilePicker.getDirectoryPath(dialogTitle: '选择要分享的文件夹');
    if (dir == null || dir.isEmpty) return;
    setState(() {
      _paths = [dir];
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
    return AlertDialog(
      title: const Text('发布分享'),
      content: SizedBox(
        width: 560,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              SegmentedButton<String>(
                segments: const [
                  ButtonSegment(value: 'file', label: Text('文件')),
                  ButtonSegment(value: 'folder', label: Text('文件夹')),
                  ButtonSegment(value: 'text', label: Text('纯文本')),
                ],
                selected: {_kind == 'multi_file' ? 'file' : _kind},
                onSelectionChanged: (s) {
                  setState(() => _kind = s.first);
                },
              ),
              const SizedBox(height: 12),
              if (_kind == 'text') ...[
                TextField(
                  controller: _textCtrl,
                  maxLines: 5,
                  decoration: InputDecoration(
                    labelText: '文本内容（服务端默认可暂存 ≤ 1 MiB）',
                    border: const OutlineInputBorder(),
                    suffixIcon: IconButton(
                      tooltip: '从剪贴板粘贴',
                      onPressed: _pasteClipboard,
                      icon: const Icon(Icons.content_paste),
                    ),
                  ),
                ),
              ] else ...[
                Wrap(
                  spacing: 8,
                  children: [
                    OutlinedButton.icon(
                      onPressed: _pickFiles,
                      icon: const Icon(Icons.attach_file),
                      label: const Text('选择文件'),
                    ),
                    OutlinedButton.icon(
                      onPressed: _pickFolder,
                      icon: const Icon(Icons.folder_open),
                      label: const Text('选择文件夹'),
                    ),
                  ],
                ),
                const SizedBox(height: 6),
                if (_paths.isEmpty)
                  const Text('未选择任何路径（桌面端按路径引用，不重复拷贝）', style: TextStyle(fontSize: 12, color: Colors.grey))
                else
                  Text(_paths.join('\n'), style: const TextStyle(fontSize: 12)),
              ],
              const SizedBox(height: 12),
              TextField(
                controller: _titleCtrl,
                decoration: const InputDecoration(
                  labelText: '标题（可选，默认取文件名）',
                  border: OutlineInputBorder(),
                  isDense: true,
                ),
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                initialValue: _ttlPreset,
                decoration: const InputDecoration(
                  labelText: '过期时间',
                  border: OutlineInputBorder(),
                  isDense: true,
                ),
                items: const [
                  DropdownMenuItem(value: '1d', child: Text('1 天')),
                  DropdownMenuItem(value: '3d', child: Text('3 天')),
                  DropdownMenuItem(value: '7d', child: Text('7 天')),
                  DropdownMenuItem(value: '30d', child: Text('30 天')),
                  DropdownMenuItem(value: 'never', child: Text('永不过期')),
                ],
                onChanged: (v) => setState(() => _ttlPreset = v ?? '7d'),
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                initialValue: _visibilityMode,
                decoration: const InputDecoration(
                  labelText: '可见范围',
                  border: OutlineInputBorder(),
                  isDense: true,
                ),
                items: const [
                  DropdownMenuItem(value: 'all_domains', child: Text('全部已加入域')),
                  DropdownMenuItem(value: 'selected_domains', child: Text('指定 (服务端, 域名)')),
                  DropdownMenuItem(value: 'link_only', child: Text('仅链接可见（单独分享）')),
                ],
                onChanged: (v) {
                  setState(() {
                    _visibilityMode = v ?? 'all_domains';
                    _syncMutexFlags();
                  });
                },
              ),
              if (_visibilityMode == 'selected_domains') ...[
                const SizedBox(height: 8),
                if (widget.domains.isEmpty)
                  const Text('尚未加入任何域', style: TextStyle(fontSize: 12, color: Colors.orange))
                else
                  Wrap(
                    spacing: 6,
                    runSpacing: 4,
                    children: widget.domains.map((d) {
                      final key = '${d.serverId}::${d.domainName}';
                      final selected = _selectedDomainKeys.contains(key);
                      final disabledByPublic = _publicProfile && d.hasPassword;
                      return FilterChip(
                        label: Text('${d.serverName}/${d.domainName}${d.hasPassword ? ' 🔒' : ''}'),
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
                const SizedBox(height: 8),
                const Text('生成 URL 的目标服务端：', style: TextStyle(fontSize: 12)),
                Wrap(
                  spacing: 6,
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
              const Divider(height: 20),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                key: const Key('switch_e2ee'),
                title: const Text('严格端到端加密（E2EE）'),
                subtitle: _e2eeDisabledByDomain
                    ? const Text(
                        '无密码域不支持域内 E2EE，请切换为「仅链接可见」以启用 #k= 加密',
                        style: TextStyle(color: Colors.orange, fontSize: 12),
                      )
                    : const Text('密文封包传输，服务端不可见内容与明文标题', style: TextStyle(fontSize: 12)),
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
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                key: const Key('switch_public_profile'),
                title: const Text('显示在个人分享主页'),
                subtitle: _publicProfileBlocked
                    ? const Text(
                        '仅公开、未加密、非单独分享且未绑定有密码域的条目可展示在个人主页',
                        style: TextStyle(fontSize: 12, color: Colors.grey),
                      )
                    : const Text(
                        '该分享将在个人主页对任何拿到主页链接的人公开可见',
                        style: TextStyle(fontSize: 12, color: Colors.amber),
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
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                key: const Key('switch_domain_auth'),
                title: const Text('打开链接时要求校验所属域密码'),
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
                Padding(
                  padding: const EdgeInsets.only(bottom: 10),
                  child: DropdownButtonFormField<String>(
                    initialValue: _authDomainName,
                    decoration: const InputDecoration(
                      labelText: '限定校验域（可选）',
                      border: OutlineInputBorder(),
                      isDense: true,
                    ),
                    items: [
                      const DropdownMenuItem(value: '', child: Text('任一已绑定加密域均可')),
                      for (final dn in _passwordDomainNames)
                        DropdownMenuItem(value: dn, child: Text('仅限域：$dn')),
                    ],
                    onChanged: (v) => setState(() => _authDomainName = v ?? ''),
                  ),
                ),
              ],
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _passcodeCtrl,
                      decoration: const InputDecoration(
                        labelText: '提取码（可选）',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: TextField(
                      controller: _maxDlCtrl,
                      keyboardType: TextInputType.number,
                      decoration: const InputDecoration(
                        labelText: '最大下载次数（1=阅后即焚）',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                    ),
                  ),
                ],
              ),
              if (_errorText != null) ...[
                const SizedBox(height: 10),
                Text(_errorText!, style: const TextStyle(color: Colors.redAccent, fontSize: 13)),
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
        FilledButton(
          onPressed: _submitting ? null : _submit,
          child: Text(_submitting ? '发布中…' : '发布并生成链接'),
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

  const UrlSummaryDialog({
    super.key,
    required this.title,
    required this.urls,
    this.warnings = const [],
  });

  @override
  Widget build(BuildContext context) {
    final allText = urls.map((u) => u.shareUrl).join('\n');
    return AlertDialog(
      title: Text('已生成分享链接：$title'),
      content: SizedBox(
        width: 520,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              for (final u in urls)
                Card(
                  margin: const EdgeInsets.only(bottom: 8),
                  child: ListTile(
                    title: Text(u.serverName, style: const TextStyle(fontWeight: FontWeight.w600)),
                    subtitle: SelectableText(u.shareUrl, style: const TextStyle(fontSize: 12)),
                    trailing: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        IconButton(
                          tooltip: '复制链接',
                          icon: const Icon(Icons.copy),
                          onPressed: () {
                            Clipboard.setData(ClipboardData(text: u.shareUrl));
                            ScaffoldMessenger.of(context).showSnackBar(
                              const SnackBar(content: Text('已复制链接')),
                            );
                          },
                        ),
                        IconButton(
                          tooltip: '二维码',
                          icon: const Icon(Icons.qr_code),
                          onPressed: () {
                            showDialog<void>(
                              context: context,
                              builder: (_) => AlertDialog(
                                title: Text('${u.serverName} 二维码'),
                                content: SizedBox(
                                  width: 220,
                                  height: 220,
                                  child: QrImageView(
                                    data: u.shareUrl,
                                    backgroundColor: Colors.white,
                                  ),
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
                ),
              for (final w in warnings)
                Padding(
                  padding: const EdgeInsets.only(top: 6),
                  child: Text('警告：$w', style: const TextStyle(color: Colors.orange, fontSize: 12)),
                ),
            ],
          ),
        ),
      ),
      actions: [
        if (urls.isNotEmpty)
          OutlinedButton.icon(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: allText));
              ScaffoldMessenger.of(context).showSnackBar(
                const SnackBar(content: Text('已复制全部链接')),
              );
            },
            icon: const Icon(Icons.copy_all),
            label: const Text('复制全部链接'),
          ),
        FilledButton(
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('完成'),
        ),
      ],
    );
  }
}
