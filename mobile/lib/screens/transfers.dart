import 'package:flutter/material.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../api.dart';
import '../upload_queue.dart';
import '../transfer_policy.dart';
import '../background.dart';

class TransfersScreen extends StatefulWidget {
  final CloudBoxApi api;
  const TransfersScreen({super.key, required this.api});
  @override
  State<TransfersScreen> createState() => _TransfersScreenState();
}

class _TransfersScreenState extends State<TransfersScreen> {
  UploadQueue? queue;
  String? error;
  String? backgroundReason;
  TransferPolicy policy = const TransferPolicy();
  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final q = await UploadQueue.forAccount(widget.api);
      final p = await TransferPolicy.load();
      final preferences = await SharedPreferences.getInstance();
      await preferences.reload();
      if (!mounted) return;
      setState(() {
        queue = q;
        policy = p;
        error = null;
        backgroundReason = preferences.getString('autoupload_wait_reason');
      });
      q.addListener(_changed);
    } catch (_) {
      if (mounted) {
        setState(() => error = 'Не удалось прочитать журнал передач');
      }
    }
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  void dispose() {
    queue?.removeListener(_changed);
    super.dispose();
  }

  Future<void> _save(TransferPolicy value) async {
    await value.save();
    if (mounted) setState(() => policy = value);
    try {
      await BackgroundUpload.cancel();
      await BackgroundUpload.schedule();
    } catch (_) {}
  }

  Future<void> _perform(Future<void> Function() action) async {
    try {
      await action();
    } catch (_) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text(
              'Не удалось сохранить изменение. Проверьте место на устройстве и повторите.',
            ),
          ),
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(title: const Text('Передачи')),
    body: error != null
        ? Center(child: Text(error!))
        : queue == null
        ? const Center(child: CircularProgressIndicator())
        : ListView(
            children: [
              if (queue!.lastError != null)
                ListTile(title: Text(queue!.lastError!)),
              if (backgroundReason != null)
                ListTile(
                  leading: const Icon(Icons.cloud_upload_outlined),
                  title: const Text('Последнее ожидание автозагрузки'),
                  subtitle: Text(backgroundReason!),
                ),
              SwitchListTile(
                title: const Text('Разрешить мобильную сеть'),
                subtitle: const Text(
                  'Включает роуминг. Может расходовать платный трафик. По умолчанию — только Wi-Fi.',
                ),
                value: policy.mobile,
                onChanged: (v) => _save(
                  TransferPolicy(
                    mobile: v,
                    mobileVideoLimitMb: policy.mobileVideoLimitMb,
                  ),
                ),
              ),
              ListTile(
                title: const Text('Лимит видео в мобильной сети'),
                trailing: DropdownButton<int>(
                  value: policy.mobileVideoLimitMb,
                  items: [5, 20, 50, 100, 500]
                      .map(
                        (n) => DropdownMenuItem(value: n, child: Text('$n МБ')),
                      )
                      .toList(),
                  onChanged: (v) {
                    if (v != null) {
                      _save(
                        TransferPolicy(
                          mobile: policy.mobile,
                          mobileVideoLimitMb: v,
                        ),
                      );
                    }
                  },
                ),
              ),
              const Padding(
                padding: EdgeInsets.all(16),
                child: Text(
                  'Задания сохраняются при закрытии приложения. Продолжите нужное задание после запуска. Пауза и отмена применяются после текущей части; уже подтверждённый сервером файл не удаляется. Заряд ниже 15% приостанавливает новые части.',
                ),
              ),
              if (queue!.jobs.isEmpty)
                const ListTile(title: Text('Передач пока нет')),
              for (final job in queue!.jobs.reversed)
                ListTile(
                  title: Text(job.name),
                  subtitle: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text('${formatSize(job.size)} · ${_label(job.state)}'),
                      if (job.detail.isNotEmpty) Text(job.detail),
                      LinearProgressIndicator(value: job.progress),
                      Wrap(
                        children: [
                          if (job.state == 'running' || job.state == 'queued')
                            TextButton(
                              onPressed: () =>
                                  _perform(() => queue!.pause(job)),
                              child: const Text('Пауза'),
                            ),
                          if ([
                            'paused',
                            'failed',
                            'waiting',
                          ].contains(job.state))
                            TextButton(
                              onPressed: () =>
                                  _perform(() => queue!.retry(job)),
                              child: const Text('Продолжить'),
                            ),
                          if (job.state == 'waiting')
                            TextButton(
                              onPressed: () async {
                                final yes = await showDialog<bool>(
                                  context: context,
                                  builder: (ctx) => AlertDialog(
                                    title: const Text(
                                      'Загрузить через текущую сеть?',
                                    ),
                                    content: const Text(
                                      'Возможен расход мобильного трафика и роуминга. Ограничение низкого заряда сохраняется.',
                                    ),
                                    actions: [
                                      TextButton(
                                        onPressed: () =>
                                            Navigator.pop(ctx, false),
                                        child: const Text('Нет'),
                                      ),
                                      FilledButton(
                                        onPressed: () =>
                                            Navigator.pop(ctx, true),
                                        child: const Text('Загрузить'),
                                      ),
                                    ],
                                  ),
                                );
                                if (yes == true) {
                                  await _perform(
                                    () => queue!.retry(
                                      job,
                                      overrideNetwork: true,
                                    ),
                                  );
                                }
                              },
                              child: const Text('Загрузить сейчас'),
                            ),
                          if (!['completed', 'cancelled'].contains(job.state))
                            TextButton(
                              onPressed: () =>
                                  _perform(() => queue!.cancel(job)),
                              child: const Text('Отменить'),
                            ),
                        ],
                      ),
                    ],
                  ),
                ),
            ],
          ),
  );
}

String _label(String state) =>
    const {
      'queued': 'В очереди',
      'running': 'Загрузка',
      'paused': 'Пауза',
      'waiting': 'Ожидание',
      'failed': 'Ошибка',
      'completed': 'Готово',
      'cancelled': 'Отменено',
    }[state] ??
    state;
