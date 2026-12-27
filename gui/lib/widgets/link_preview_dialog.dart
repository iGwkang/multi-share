import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';

import '../models/models.dart';
import '../services/local_api_client.dart';

/// 分享预览与下载确认弹窗（支持 multishare://open?url=... 深链与手动粘贴链接）。
class LinkPreviewDialog extends StatefulWidget {
  final String? initialUrl;
  final String defaultOutputDir;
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
    bool zipMode,
  }) onDownload;

  const LinkPreviewDialog({
    super.key,
    this.initialUrl,
    required this.defaultOutputDir,
    required this.onInspect,
    required this.onDownload,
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
    setState(() {
      _downloading = true;
      _errorText = null;
      _doneMessage = null;
    });
    try {
      final res = await widget.onDownload(
        rawUrl: _urlCtrl.text.trim(),
        outputDir: _outputDir,
        passcode: _passcodeCtrl.text.trim(),
        domainName: _domainCtrl.text.trim(),
        domainPassword: _domainPwdCtrl.text,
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
    final insp = _insp;
    return AlertDialog(
      title: const Text('打开分享链接预览'),
      content: SizedBox(
        width: 500,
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
                      decoration: const InputDecoration(
                        labelText: '分享链接（https:// 或 multishare://）',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  FilledButton.tonal(
                    onPressed: _loading ? null : _inspect,
                    child: Text(_loading ? '解析中…' : '预览'),
                  ),
                ],
              ),
              if (insp != null) ...[
                const SizedBox(height: 14),
                Card(
                  child: Padding(
                    padding: const EdgeInsets.all(12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          insp.decryptedName.isNotEmpty ? insp.decryptedName : (insp.unlocked ? '未命名分享' : '受保护分享'),
                          style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w600),
                        ),
                        const SizedBox(height: 6),
                        Wrap(
                          spacing: 10,
                          runSpacing: 4,
                          children: [
                            Text('类型：${insp.kind}', style: const TextStyle(fontSize: 12)),
                            Text('大小：${formatBytes(insp.totalSize)}', style: const TextStyle(fontSize: 12)),
                            Text('预计链路：${transportLabel(insp.estimatedPath)}', style: const TextStyle(fontSize: 12)),
                            if (insp.publisherNickname.isNotEmpty)
                              Text('发送者：${insp.publisherNickname}', style: const TextStyle(fontSize: 12)),
                            if (insp.e2eeEnabled)
                              const Text('E2EE 加密', style: TextStyle(fontSize: 12, color: Colors.green)),
                          ],
                        ),
                      ],
                    ),
                  ),
                ),
                if (!insp.unlocked) ...[
                  const SizedBox(height: 10),
                  if (insp.passcodeRequired)
                    TextField(
                      controller: _passcodeCtrl,
                      decoration: const InputDecoration(
                        labelText: '请输入提取码',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                    ),
                  if (insp.domainAuthRequired) ...[
                    const SizedBox(height: 8),
                    TextField(
                      controller: _domainCtrl,
                      decoration: const InputDecoration(
                        labelText: '所属域名',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                    ),
                    const SizedBox(height: 8),
                    TextField(
                      controller: _domainPwdCtrl,
                      obscureText: true,
                      decoration: const InputDecoration(
                        labelText: '域密码',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                    ),
                  ],
                  const SizedBox(height: 8),
                  FilledButton.tonal(
                    onPressed: _loading ? null : _inspect,
                    child: const Text('验证并刷新预览'),
                  ),
                ],
                const SizedBox(height: 10),
                Row(
                  children: [
                    Expanded(
                      child: Text('保存目录：$_outputDir', style: const TextStyle(fontSize: 12)),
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
                if (insp.fileCount > 1)
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: const Text('打包为 ZIP 下载'),
                    value: _zipMode,
                    onChanged: (v) => setState(() => _zipMode = v),
                  ),
              ],
              if (_errorText != null) ...[
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: Colors.red.withValues(alpha: 0.12),
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: Colors.redAccent),
                  ),
                  child: Text(_errorText!, style: const TextStyle(color: Colors.redAccent, fontSize: 13)),
                ),
              ],
              if (_doneMessage != null) ...[
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: Colors.green.withValues(alpha: 0.12),
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: Colors.green),
                  ),
                  child: Text(_doneMessage!, style: const TextStyle(color: Colors.green, fontSize: 13)),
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
        FilledButton(
          key: const Key('btn_confirm_download'),
          onPressed: (insp == null || !insp.unlocked || _downloading) ? null : _download,
          child: Text(_downloading ? '下载中…' : '确认下载'),
        ),
      ],
    );
  }
}
