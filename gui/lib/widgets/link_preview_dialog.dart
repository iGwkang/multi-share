import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../models/models.dart';
import '../services/local_api_client.dart';
import '../theme/app_theme.dart';
import 'ui_kit.dart';

/// 分享预览弹窗确认下载时回传的参数载荷。
typedef LinkDownloadRequest = ({
  String rawUrl,
  String outputDir,
  String passcode,
  String domainName,
  String domainPassword,
  int fileIndex,
  bool zipMode,
});

/// 分享预览与下载确认弹窗（支持目录树/单文件选择、暂存文本在线预览、域内 E2EE 密码解包与深链打开）。
class LinkPreviewDialog extends StatefulWidget {
  final String? initialUrl;
  final String defaultOutputDir;
  final bool closeOnConfirm;
  final Future<LinkInspection> Function({
    required String url,
    String passcode,
    String domainName,
    String domainPassword,
  }) onInspect;
  final Future<({String savePath, String transportMode})> Function({
    required String rawUrl,
    required String outputDir,
    String passcode,
    String domainName,
    String domainPassword,
    int fileIndex,
    bool zipMode,
  })? onDownload;

  const LinkPreviewDialog({
    super.key,
    this.initialUrl,
    required this.defaultOutputDir,
    this.closeOnConfirm = false,
    required this.onInspect,
    this.onDownload,
  });

  @override
  State<LinkPreviewDialog> createState() => _LinkPreviewDialogState();
}

class _LinkPreviewDialogState extends State<LinkPreviewDialog> {
  final _urlCtrl = TextEditingController();
  final _passcodeCtrl = TextEditingController();
  final _domainCtrl = TextEditingController();
  final _domainPwdCtrl = TextEditingController();

  late String _outputDir;
  LinkInspection? _insp;
  bool _loading = false;
  bool _downloading = false;
  bool _zipMode = false;
  int _selectedFileIndex = 0;
  String? _errorText;
  String? _doneMessage;

  @override
  void initState() {
    super.initState();
    _outputDir = widget.defaultOutputDir;
    if (widget.initialUrl != null && widget.initialUrl!.isNotEmpty) {
      _urlCtrl.text = widget.initialUrl!;
      WidgetsBinding.instance.addPostFrameCallback((_) => _inspect());
    }
  }

  @override
  void dispose() {
    _urlCtrl.dispose();
    _passcodeCtrl.dispose();
    _domainCtrl.dispose();
    _domainPwdCtrl.dispose();
    super.dispose();
  }

  Future<void> _pasteUrl() async {
    final data = await Clipboard.getData(Clipboard.kTextPlain);
    if (data?.text != null && data!.text!.trim().isNotEmpty) {
      setState(() => _urlCtrl.text = data.text!.trim());
      await _inspect();
    }
  }

  Future<void> _inspect() async {
    final raw = _urlCtrl.text.trim();
    if (raw.isEmpty) {
      setState(() => _errorText = '请输入 https:// 或 multishare:// 链接');
      return;
    }
    setState(() {
      _loading = true;
      _errorText = null;
      _doneMessage = null;
    });
    try {
      final insp = await widget.onInspect(
        url: raw,
        passcode: _passcodeCtrl.text.trim(),
        domainName: _domainCtrl.text.trim(),
        domainPassword: _domainPwdCtrl.text,
      );
      if (!mounted) return;
      setState(() {
        _insp = insp;
        _zipMode = insp.kind == 'folder' || insp.kind == 'multi_file';
        _selectedFileIndex = insp.entries.isNotEmpty ? insp.entries.first.index : 0;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorText = _formatErr(e));
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _download() async {
    final insp = _insp;
    if (insp == null) return;
    if (widget.closeOnConfirm) {
      final LinkDownloadRequest req = (
        rawUrl: _urlCtrl.text.trim(),
        outputDir: _outputDir,
        passcode: _passcodeCtrl.text.trim(),
        domainName: _domainCtrl.text.trim(),
        domainPassword: _domainPwdCtrl.text,
        fileIndex: _selectedFileIndex,
        zipMode: _zipMode,
      );
      Navigator.of(context).pop(req);
      return;
    }
    final onDownload = widget.onDownload;
    if (onDownload == null) return;
    setState(() {
      _downloading = true;
      _errorText = null;
      _doneMessage = null;
    });
    try {
      final res = await onDownload(
        rawUrl: _urlCtrl.text.trim(),
        outputDir: _outputDir,
        passcode: _passcodeCtrl.text.trim(),
        domainName: _domainCtrl.text.trim(),
        domainPassword: _domainPwdCtrl.text,
        fileIndex: _selectedFileIndex,
        zipMode: _zipMode,
      );
      if (!mounted) return;
      setState(() {
        _doneMessage = '下载完成（链路：${transportLabel(res.transportMode)}）\n已保存至：${res.savePath}';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _errorText = _formatErr(e));
    } finally {
      if (mounted) setState(() => _downloading = false);
    }
  }

  String _formatErr(Object e) {
    if (e is ApiException) {
      return e.toString();
    }
    return e.toString();
  }

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final insp = _insp;
    final needsDomainUnlock = insp != null &&
        (!insp.unlocked && insp.domainAuthRequired ||
            (insp.unlocked && insp.e2eeEnabled && !insp.hasHashKey && insp.domainKeyUnlockAvailable));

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
            child: Icon(Icons.link_rounded, size: 20, color: c.accent),
          ),
          const SizedBox(width: 10),
          const Expanded(child: Text('打开分享链接预览')),
          IconButton(
            tooltip: '关闭',
            visualDensity: VisualDensity.compact,
            onPressed: () => Navigator.of(context).pop(),
            icon: const Icon(Icons.close_rounded, size: 19),
          ),
        ],
      ),
      content: SizedBox(
        width: 560,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _urlCtrl,
                      onSubmitted: (_) => _inspect(),
                      decoration: InputDecoration(
                        labelText: '分享链接（https:// 或 multishare://）',
                        suffixIcon: IconButton(
                          tooltip: '粘贴剪贴板并解析',
                          onPressed: _loading ? null : _pasteUrl,
                          icon: const Icon(Icons.content_paste_rounded, size: 18),
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  FilledButton.tonal(
                    onPressed: _loading ? null : _inspect,
                    child: Text(_loading ? '解析中…' : '解析预览'),
                  ),
                ],
              ),
              if (insp != null) ...[
                const SizedBox(height: 14),
                Container(
                  padding: const EdgeInsets.all(14),
                  decoration: BoxDecoration(
                    color: c.surfaceRecessed,
                    borderRadius: BorderRadius.circular(12),
                    border: Border.all(color: c.border),
                  ),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      FileKindBadge(kind: insp.kind, size: 42),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              insp.decryptedName.isNotEmpty
                                  ? insp.decryptedName
                                  : (insp.unlocked ? '未命名分享' : '受保护分享'),
                              style: textTheme.titleMedium,
                            ),
                            const SizedBox(height: 8),
                            Wrap(
                              spacing: 6,
                              runSpacing: 6,
                              children: [
                                StatusPill(label: formatBytes(insp.totalSize), tone: PillTone.neutral),
                                StatusPill(
                                  label: '链路：${transportLabel(insp.estimatedPath)}',
                                  tone: transportTone(insp.estimatedPath),
                                ),
                                if (insp.publisherNickname.isNotEmpty)
                                  StatusPill(label: '发送者：${insp.publisherNickname}', tone: PillTone.neutral),
                                if (insp.e2eeEnabled)
                                  const StatusPill(
                                    label: 'E2EE 加密',
                                    tone: PillTone.e2ee,
                                    icon: Icons.lock_outline_rounded,
                                  ),
                              ],
                            ),
                          ],
                        ),
                      ),
                    ],
                  ),
                ),
                if (insp.cachedTextPreview.isNotEmpty) ...[
                  const SizedBox(height: 12),
                  Row(
                    children: [
                      Text('暂存文本内容预览', style: textTheme.labelLarge),
                      const Spacer(),
                      TextButton.icon(
                        onPressed: () {
                          Clipboard.setData(ClipboardData(text: insp.cachedTextPreview));
                          ScaffoldMessenger.of(context).showSnackBar(
                            const SnackBar(content: Text('已复制文本内容')),
                          );
                        },
                        icon: const Icon(Icons.copy_rounded, size: 16),
                        label: const Text('复制文本'),
                      ),
                    ],
                  ),
                  Container(
                    width: double.infinity,
                    constraints: const BoxConstraints(maxHeight: 170),
                    padding: const EdgeInsets.all(12),
                    decoration: BoxDecoration(
                      color: c.surfaceRecessed,
                      borderRadius: BorderRadius.circular(10),
                      border: Border.all(color: c.borderStrong),
                    ),
                    child: SingleChildScrollView(
                      child: SelectableText(
                        insp.cachedTextPreview,
                        style: AppTypography.mono(context, fontSize: 12.5),
                      ),
                    ),
                  ),
                ],
                if (insp.unlocked && insp.entries.isNotEmpty && insp.kind != 'text') ...[
                  const SizedBox(height: 12),
                  Text('目录与文件列表（点选可单文件下载）', style: textTheme.labelLarge),
                  const SizedBox(height: 6),
                  ConstrainedBox(
                    constraints: const BoxConstraints(maxHeight: 180),
                    child: Material(
                      color: c.surfaceRecessed,
                      shape: RoundedRectangleBorder(
                        borderRadius: BorderRadius.circular(10),
                        side: BorderSide(color: c.border),
                      ),
                      clipBehavior: Clip.antiAlias,
                      child: ListView.separated(
                        shrinkWrap: true,
                        itemCount: insp.entries.length,
                        separatorBuilder: (_, _) => Divider(color: c.border.withValues(alpha: 0.6)),
                        itemBuilder: (ctx, i) {
                          final e = insp.entries[i];
                          final parts = e.path.split(RegExp(r'[/\\]')).where((p) => p.isNotEmpty).toList();
                          final depth = parts.length > 1 ? parts.length - 1 : 0;
                          final name = parts.isNotEmpty ? parts.last : e.path;
                          final selected = !_zipMode && _selectedFileIndex == e.index;
                          return ListTile(
                            dense: true,
                            selected: selected,
                            selectedTileColor: c.accent.withValues(alpha: 0.12),
                            contentPadding: EdgeInsets.only(left: 12.0 + depth * 14.0, right: 12),
                            leading: Icon(
                              selected ? Icons.radio_button_checked_rounded : Icons.insert_drive_file_outlined,
                              size: 16,
                              color: selected ? c.accent : c.textSecondary,
                            ),
                            title: Text(
                              depth > 0 ? '└ $name' : name,
                              style: textTheme.bodySmall?.copyWith(
                                color: selected ? c.textPrimary : c.textSecondary,
                                fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
                              ),
                              overflow: TextOverflow.ellipsis,
                            ),
                            trailing: Text(
                              formatBytes(e.size),
                              style: AppTypography.tabular(textTheme.labelSmall!.copyWith(color: c.textMuted)),
                            ),
                            onTap: () {
                              setState(() {
                                _zipMode = false;
                                _selectedFileIndex = e.index;
                              });
                            },
                          );
                        },
                      ),
                    ),
                  ),
                ],
                if (!insp.unlocked || needsDomainUnlock) ...[
                  const SizedBox(height: 12),
                  Container(
                    padding: const EdgeInsets.all(12),
                    decoration: BoxDecoration(
                      color: c.surfaceRecessed,
                      borderRadius: BorderRadius.circular(10),
                      border: Border.all(color: c.warning.withValues(alpha: 0.35)),
                    ),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        if (!insp.unlocked && insp.passcodeRequired)
                          TextField(
                            controller: _passcodeCtrl,
                            decoration: const InputDecoration(labelText: '请输入提取码'),
                          ),
                        if (needsDomainUnlock) ...[
                          if (!insp.unlocked && insp.passcodeRequired) const SizedBox(height: 10),
                          TextField(
                            controller: _domainCtrl,
                            decoration: const InputDecoration(
                              labelText: '所属域名（用于校验或解包域内 E2EE 密钥）',
                            ),
                          ),
                          const SizedBox(height: 10),
                          TextField(
                            controller: _domainPwdCtrl,
                            obscureText: true,
                            decoration: const InputDecoration(labelText: '域密码'),
                          ),
                        ],
                        const SizedBox(height: 10),
                        FilledButton.tonal(
                          onPressed: _loading ? null : _inspect,
                          child: const Text('验证并刷新预览'),
                        ),
                      ],
                    ),
                  ),
                ],
                const SizedBox(height: 12),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                  decoration: BoxDecoration(
                    color: c.surfaceRecessed,
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: c.border),
                  ),
                  child: Row(
                    children: [
                      Icon(Icons.folder_outlined, size: 17, color: c.textSecondary),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          '保存目录：$_outputDir',
                          style: AppTypography.mono(context, fontSize: 12, color: c.textSecondary),
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                      TextButton(
                        onPressed: () async {
                          // ignore: deprecated_member_use
                          final dir = await FilePicker.getDirectoryPath(dialogTitle: '选择保存目录');
                          if (dir != null) setState(() => _outputDir = dir);
                        },
                        child: const Text('更改'),
                      ),
                    ],
                  ),
                ),
                if (insp.fileCount > 1 || insp.entries.length > 1)
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text('打包全部为 ZIP 下载', style: textTheme.titleSmall),
                    subtitle: Text(
                      _zipMode ? '将流式打包全部文件' : '仅下载上方选中的单个文件',
                      style: textTheme.labelSmall?.copyWith(color: c.textSecondary),
                    ),
                    value: _zipMode,
                    onChanged: (v) => setState(() => _zipMode = v),
                  ),
              ],
              if (_errorText != null) ...[
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: c.dangerSoft,
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: c.danger.withValues(alpha: 0.4)),
                  ),
                  child: Text(_errorText!, style: textTheme.bodySmall?.copyWith(color: c.dangerText)),
                ),
              ],
              if (_doneMessage != null) ...[
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: c.successSoft,
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: c.success.withValues(alpha: 0.4)),
                  ),
                  child: Text(_doneMessage!, style: textTheme.bodySmall?.copyWith(color: c.successText)),
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('关闭'),
        ),
        FilledButton.icon(
          key: const Key('btn_confirm_download'),
          onPressed: (insp == null || !insp.unlocked || _downloading) ? null : _download,
          icon: _downloading
              ? const SizedBox(
                  width: 15,
                  height: 15,
                  child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                )
              : const Icon(Icons.download_rounded, size: 18),
          label: Text(_downloading ? '下载中…' : '确认下载'),
        ),
      ],
    );
  }
}
