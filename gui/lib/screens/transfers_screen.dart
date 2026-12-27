import 'package:flutter/material.dart';

import '../models/models.dart';
import '../state/app_state.dart';

/// 传输队列页：展示任务进度、实时速率、实际链路徽标、暂停/断点续传/取消控制及错误原因。
class TransfersScreen extends StatelessWidget {
  final AppState state;

  const TransfersScreen({super.key, required this.state});

  Future<void> _control(BuildContext context, String taskId, String action) async {
    try {
      await state.api?.controlTransfer(taskId, action);
      await state.refreshAll();
    } catch (e) {
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('操作失败：$e')));
    }
  }

  @override
  Widget build(BuildContext context) {
    final tasks = state.transfers;
    if (tasks.isEmpty) {
      return const Center(child: Text('暂无传输任务'));
    }
    return ListView.builder(
      padding: const EdgeInsets.all(16),
      itemCount: tasks.length,
      itemBuilder: (ctx, i) {
        final t = tasks[i];
        final progress = t.totalBytes > 0 ? (t.transferredBytes / t.totalBytes).clamp(0.0, 1.0) : 0.0;
        final isFailed = t.status == 'failed';
        final isRunning = t.status == 'running' || t.status == 'connecting';
        final isResumable = t.status == 'paused' || t.status == 'failed';
        final speedText = (isRunning && t.speedBps > 0) ? ' · ${formatBytes(t.speedBps)}/s' : '';
        return Card(
          margin: const EdgeInsets.only(bottom: 10),
          child: Padding(
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Icon(
                      isFailed
                          ? Icons.error_outline
                          : (t.status == 'completed'
                              ? Icons.check_circle_outline
                              : (t.status == 'paused' ? Icons.pause_circle_outline : Icons.downloading)),
                      color: isFailed
                          ? Colors.redAccent
                          : (t.status == 'completed'
                              ? Colors.green
                              : (t.status == 'paused' ? Colors.amber : null)),
                    ),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(t.title, style: const TextStyle(fontWeight: FontWeight.w600)),
                    ),
                    if (t.transportMode.isNotEmpty)
                      Chip(
                        label: Text(transportLabel(t.transportMode), style: const TextStyle(fontSize: 11)),
                        visualDensity: VisualDensity.compact,
                      ),
                    if (isRunning)
                      IconButton(
                        tooltip: '暂停（保留断点）',
                        icon: const Icon(Icons.pause, size: 18),
                        onPressed: () => _control(context, t.taskId, 'pause'),
                      ),
                    if (isResumable)
                      IconButton(
                        tooltip: '断点续传 / 重试',
                        icon: const Icon(Icons.play_arrow, size: 18),
                        onPressed: () => _control(context, t.taskId, 'resume'),
                      ),
                    if (isRunning || t.status == 'paused')
                      IconButton(
                        tooltip: '取消并清理临时文件',
                        icon: const Icon(Icons.stop, size: 18),
                        onPressed: () => _control(context, t.taskId, 'cancel'),
                      ),
                    IconButton(
                      tooltip: '移除记录',
                      icon: const Icon(Icons.close, size: 18),
                      onPressed: () async {
                        await state.api?.deleteTransfer(t.taskId);
                        await state.refreshAll();
                      },
                    ),
                  ],
                ),
                const SizedBox(height: 6),
                LinearProgressIndicator(value: t.status == 'completed' ? 1.0 : progress),
                const SizedBox(height: 6),
                Text(
                  '${formatBytes(t.transferredBytes)} / ${formatBytes(t.totalBytes)} · 状态：${t.status}$speedText',
                  style: const TextStyle(fontSize: 12, color: Colors.grey),
                ),
                if (isFailed && t.errorMessage.isNotEmpty) ...[
                  const SizedBox(height: 6),
                  Text(
                    '错误 [${t.errorCode}]: ${t.errorMessage}',
                    style: const TextStyle(color: Colors.redAccent, fontSize: 12),
                  ),
                ],
              ],
            ),
          ),
        );
      },
    );
  }
}
