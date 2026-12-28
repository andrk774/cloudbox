import 'package:flutter/material.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../api.dart';
import '../upload_queue.dart';
import '../transfer_policy.dart';
import '../background.dart';
import '../autoupload.dart';
import '../manual_upload_scheduler.dart';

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
      if (await AutoUpload.enabled()) await BackgroundUpload.schedule();
      if (await queue?.hasPending ?? false) {
        await ManualUploadScheduler.schedule(widget.api);
      }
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
                  'По умолчанию — только Wi-Fi. Роуминг разрешается отдельно.',
                ),
                value: policy.mobile,
                onChanged: (v) => _save(
                  TransferPolicy(
                    mobile: v,
                    roaming: policy.roaming,
                    mobileVideoLimitMb: policy.mobileVideoLimitMb,
                  ),
                ),
              ),
              SwitchListTile(
                title: const Text('Разрешить роуминг'),
                subtitle: const Text(
                  'Может расходовать платный трафик. При неизвестном типе сети без этого разрешения передача ждёт Wi-Fi.',
                ),
                value: policy.roaming,
                onChanged: policy.mobile
                    ? (v) => _save(
                        TransferPolicy(
                          mobile: policy.mobile,
                          roaming: v,
                          mobileVideoLimitMb: policy.mobileVideoLimitMb,
                        ),
                      )
                    : null,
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
                          roaming: policy.roaming,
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
                  'Android продолжает очередь в фоне, когда разрешают сеть, заряд и система. После прерывания используются прежняя сессия и подтверждённые части. Пауза сохраняется до вашего нажатия «Продолжить». Отмена не удаляет уже готовый файл. Заряд ниже 15% приостанавливает новые части.',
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
