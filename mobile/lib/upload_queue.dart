import 'dart:async';
import 'dart:io';
import 'dart:math';

import 'package:flutter/foundation.dart';
import 'package:path_provider/path_provider.dart';

import 'api.dart';
import 'offline.dart';
import 'storage.dart';
import 'transfer_policy.dart';
import 'upload_journal.dart';
import 'manual_upload_scheduler.dart';

class UploadJob {
  final String id, name, path;
  final String? parent;
  final int size, modified;
  String state = 'queued', detail = '', session = '';
  double progress = 0;
  bool overrideNetwork = false;
  UploadJob(
    this.id,
    this.name,
    this.path,
    this.parent,
    this.size,
    this.modified,
  );
  Map<String, dynamic> toJson() => {
    'id': id,
    'name': name,
    'path': path,
    'parent': parent,
    'size': size,
    'modified': modified,
    'state': state,
    'detail': detail,
    'session': session,
    'progress': progress,
    'overrideNetwork': overrideNetwork,
  };
  factory UploadJob.fromJson(Map<String, dynamic> j) =>
      UploadJob(
          j['id'],
          j['name'],
          j['path'],
          j['parent'],
          j['size'],
          j['modified'],
        )
        ..state = j['state']
        ..detail = j['detail']
        ..session = j['session']
        ..progress = (j['progress'] as num).toDouble()
        ..overrideNetwork = (j['overrideNetwork'] == true);
  void update(UploadJob next) {
    state = next.state;
    detail = next.detail;
    session = next.session;
    progress = next.progress;
    overrideNetwork = next.overrideNetwork;
  }
}

class _TransferStopped implements Exception {
  final String state, detail;
  _TransferStopped([
    this.state = 'queued',
    this.detail = 'Передача продолжится в фоне',
  ]);
}

/// One transactional journal shared by foreground and headless workers.
/// Pauses, cancellation, session IDs and worker leases are never overwritten by a stale UI snapshot.
class UploadQueue extends ChangeNotifier {
  final CloudBoxApi api;
  final File journal;
  final Future<bool> Function() accountCurrent;
  final Future<String?> Function(UploadJob) policyReason;
  final Future<void> Function()? schedule;
  final jobs = <UploadJob>[];
  UploadJournal? _store;
  Future<void>? _initializing, _active;
  Timer? _poll;
  bool _closed = false;
  String? lastError;
  static final _instances = <String, Future<UploadQueue>>{};
  UploadQueue(
    this.api,
    this.journal, {
    required this.accountCurrent,
    required this.policyReason,
    this.schedule,
  });
  static Future<UploadQueue> _create(
    CloudBoxApi api, {
    bool foreground = true,
  }) async {
    final key = OfflineStore.accountKey(api.base.toString(), api.user);
    final dir = await getApplicationSupportDirectory();
    final queue = UploadQueue(
      api,
      File('${dir.path}/upload-queue/$key/jobs.json'),
      accountCurrent: () async {
        final a = await Storage.load();
        return a != null &&
            a.user == api.user &&
            CloudBoxApi.normalizeServer(a.server) == api.base;
      },
      policyReason: (job) async => (await TransferPolicy.load()).currentReason(
        size: job.size,
        video: RegExp(
          r'\.(mp4|mkv|mov|webm|avi)$',
          caseSensitive: false,
        ).hasMatch(job.name),
        overrideNetwork: job.overrideNetwork,
      ),
      schedule: foreground ? () => ManualUploadScheduler.schedule(api) : null,
    );
    await queue.initialize();
    if (foreground) {
      queue._poll = Timer.periodic(const Duration(seconds: 1), (_) {
        if (queue.hasListeners) unawaited(queue.refresh().catchError((_) {}));
      });
      if (await queue._store!.hasPending) unawaited(queue._requestRun());
    }
    return queue;
  }

  static Future<UploadQueue> forWorker(CloudBoxApi api) =>
      _create(api, foreground: false);
  static Future<UploadQueue> forAccount(CloudBoxApi api) async {
    final key = OfflineStore.accountKey(api.base.toString(), api.user);
    final pending = _instances.putIfAbsent(key, () => _create(api));
    try {
      return await pending;
    } catch (_) {
      if (identical(_instances[key], pending)) _instances.remove(key);
      rethrow;
    }
  }

  Future<void> initialize() async {
    final pending = _initializing ??= () async {
      _store = await UploadJournal.open(journal);
      await refresh();
    }();
    try {
      await pending;
    } catch (_) {
      _initializing = null;
      rethrow;
    }
  }

  Future<void> refresh() async {
    if (_closed || _store == null) return;
    final rows = await _store!.list();
    if (_closed) return;
    final byId = {for (final j in jobs) j.id: j};
    final restored = <UploadJob>[];
    for (final row in rows) {
      final next = UploadJob.fromJson(row), old = byId[row['id']];
      if (old != null) {
        old.update(next);
        restored.add(old);
      } else {
        restored.add(next);
      }
    }
    jobs
      ..clear()
      ..addAll(restored);
    notifyListeners();
  }

  Future<void> _requestRun() async {
    if (_closed) return;
    try {
      await schedule?.call();
    } catch (_) {
      lastError = 'Фоновый запуск недоступен. Передача продолжится, пока приложение открыто.';
      notifyListeners();
    }
    unawaited(run());
  }

  Future<void> enqueue(File file, String name, String? parent) async {
    await initialize();
    if (_closed) return;
    final stat = await file.stat();
    final job = UploadJob(
      '${DateTime.now().microsecondsSinceEpoch}-${Random().nextInt(1 << 32)}',
      name,
      file.path,
      parent,
      stat.size,
      stat.modified.millisecondsSinceEpoch,
    );
    await _store!.add(job.toJson());
    await refresh();
    await _requestRun();
  }

  Future<void> pause(UploadJob job) async {
    await _store!.control(
      job.id,
      'paused',
      detail: 'Приостановлено пользователем',
    );
    await refresh();
  }

  Future<void> cancel(UploadJob job) async {
    await _store!.control(job.id, 'cancelled', detail: 'Отменено');
    await refresh();
    // Running workers see cancellation at their next checkpoint. Do not wait for
    // network completion on the UI isolate; a periodic worker never claims it again.
    if (_active == null && job.session.isNotEmpty && await accountCurrent()) {
      try {
        await api.cancelUpload(job.session);
      } catch (_) {
        /* Remains cancelled locally. */
      }
    }
  }

  Future<void> retry(UploadJob job, {bool overrideNetwork = false}) async {
    if (_closed) return;
    await _store!.control(job.id, 'queued', overrideNetwork: overrideNetwork);
    await refresh();
    await _requestRun();
  }

  Future<bool> get hasPending async =>
      !_closed && _store != null && await _store!.hasPending;
  Future<void> run({Duration budget = const Duration(minutes: 4)}) async {
    await initialize();
    if (_active != null || _closed) return;
    final done = Completer<void>();
    _active = done.future;
    final owner =
        '${DateTime.now().microsecondsSinceEpoch}-${Random().nextInt(1 << 32)}';
    final deadline = DateTime.now().add(budget), visited = <String>{};
    lastError = null;
    try {
      while (!_closed && DateTime.now().isBefore(deadline)) {
        if (!await accountCurrent()) break;
        final row = await _store!.claim(owner, except: visited);
        if (row == null) break;
        final job = UploadJob.fromJson(row);
        visited.add(job.id);
        await refresh();
        var terminal = 'completed', detail = 'Загружено';
        try {
          Future<void> checkpoint() async {
            if (_closed || !await accountCurrent()) {
              throw _TransferStopped('paused', 'Аккаунт изменился');
            }
            if (!DateTime.now().isBefore(deadline)) throw _TransferStopped();
            if (!await _store!.checkpoint(
              job.id,
              owner,
              progress: job.progress,
            )) {
              throw _TransferStopped();
            }
            final why = await policyReason(job);
            if (why != null) throw _TransferStopped('waiting', why);
          }

          await checkpoint();
          final file = File(job.path), stat = await File(job.path).stat();
          if (stat.size != job.size ||
              stat.modified.millisecondsSinceEpoch != job.modified) {
            throw const FileSystemException(
              'Исходный файл изменился или недоступен',
            );
          }
          final source = await file.open();
          try {
            await api.upload(
              parent: job.parent,
              name: job.name,
              size: job.size,
              forceResumable: true,
              resumeId: job.session.isEmpty ? null : job.session,
              onSession: (id) async {
                job.session = id;
                if (!await _store!.checkpoint(job.id, owner, session: id)) {
                  throw _TransferStopped();
                }
              },
              checkpoint: checkpoint,
              read: (offset, length) async {
                await checkpoint();
                await source.setPosition(offset);
                return Uint8List.fromList(await source.read(length));
              },
              onProgress: (value) {
                job.progress = value;
                final local = jobs.where((j) => j.id == job.id).firstOrNull;
                if (local != null) local.progress = value;
                notifyListeners();
              },
            );
          } finally {
            await source.close();
          }
        } on _TransferStopped catch (e) {
          terminal = e.state;
          detail = e.detail;
        } on ApiException catch (e) {
          terminal = 'failed';
          detail = e.status == 507
              ? 'Недостаточно места на сервере'
              : e.status == 404 && job.session.isNotEmpty
              ? 'Сессия недоступна. Проверьте файл на сервере: новая сессия может создать дубликат.'
              : e.message;
        } catch (_) {
          terminal = 'failed';
          detail = 'Не удалось продолжить: проверьте сеть и исходный файл';
        }
        await _store!.release(
          job.id,
          owner,
          terminal,
          detail,
          progress: terminal == 'completed' ? 1 : job.progress,
        );
        await refresh();
        final actual = jobs.where((j) => j.id == job.id).firstOrNull;
        if (actual?.state == 'cancelled' &&
            job.session.isNotEmpty &&
            await accountCurrent()) {
          try {
            await api.cancelUpload(job.session);
          } catch (_) {}
        }
      }
      await refresh();
    } catch (_) {
      lastError = 'Не удалось сохранить очередь. Проверьте свободное место на устройстве.';
      notifyListeners();
    } finally {
      _active = null;
      done.complete();
    }
  }

  Future<void> closeWorker() async {
    _closed = true;
    _poll?.cancel();
    await _active;
    await _store?.close();
  }

  Future<void> closeForSignOut() async {
    _closed = true;
    _poll?.cancel();
    try {
      await _store?.clear();
    } catch (_) {}
    // The active request checks account/lease before another chunk; avoid waiting
    // for a blocked socket on the sign-out path, close DB after writer finishes.
    final active = _active;
    if (active != null) {
      unawaited(
        active
            .whenComplete(() async {
              await _store?.close();
            })
            .catchError((_) {}),
      );
    } else {
      try {
        await _store?.close();
      } catch (_) {}
    }
  }

  static Future<void> clearAccount(CloudBoxApi api) async {
    final key = OfflineStore.accountKey(api.base.toString(), api.user);
    final pending = _instances.remove(key);
    try {
      if (pending != null) await (await pending).closeForSignOut();
    } catch (_) {}
    try {
      await ManualUploadScheduler.cancel(api);
    } catch (_) {}
    // Also clear a journal used only by a headless engine. Clearing rows revokes
    // its lease atomically; the old worker cannot publish completion afterward.
    try {
      final dir = await getApplicationSupportDirectory();
      final legacy = File('${dir.path}/upload-queue/$key/jobs.json');
      if (await legacy.exists()) await legacy.delete();
      if (!await File('${legacy.path}.db').exists()) return;
      final store = await UploadJournal.open(legacy);
      try {
        await store.clear();
      } finally {
        await store.close();
      }
    } catch (_) {}
  }
}
