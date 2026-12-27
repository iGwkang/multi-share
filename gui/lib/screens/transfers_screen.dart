import 'package:flutter/material.dart';

import '../models/models.dart';
import '../state/app_state.dart';

/// 传输队列页：展示任务进度、实际链路徽标以及错误原因（含 ERR_P2P_FAILED_RELAY_DISABLED）。
class TransfersScreen extends StatelessWidget {
  final AppState state;

  const TransfersScreen({super.key, required this.state});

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
        return Card(
          margin: const EdgeInsets.only(bottom: 10),
          child: Padding(
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Icon(isFailed ? Icons.error_outline : (t.status == 'completed' ? Icons.check_circle_outline : Icons.downloading),
                        color: isFailed ? Colors.redAccent : (t.status == 'completed' ? Colors.green : null)),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(t.title, style: const TextStyle(fontWeight: FontWeight.w600)),
                    ),
                    if (t.transportMode.isNotEmpty)
                      Chip(label: Text(transportLabel(t.transportMode), style: const TextStyle(fontSize: 11)), visualDensity: VisualDensity.compact),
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
                  '${formatBytes(t.transferredBytes)} / ${formatBytes(t.totalBytes)} · 状态：${t.status}',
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
