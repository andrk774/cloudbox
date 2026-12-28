import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:path_provider/path_provider.dart';

import 'api.dart';
import 'offline.dart';
import 'storage.dart';
import 'transfer_policy.dart';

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
        ..progress = (j['progress'] as num).toDouble();
}

class _TransferStopped implements Exception {}

/// Account-scoped journal. Only explicit retry resumes after process death.
/// HTTP sessions are persisted before any chunk; no second session on an ambiguous result.
class UploadQueue extends ChangeNotifier {
  final CloudBoxApi api;
  final File journal;
  final Future<bool> Function() accountCurrent;
  final Future<String?> Function(UploadJob) policyReason;
  final jobs = <UploadJob>[];
  Future<void> _writes = Future.value();
  Future<void>? _active;
  bool _closed = false;
  String? lastError;
  static final _instances = <String, Future<UploadQueue>>{};
  UploadQueue(
    this.api,
    this.journal, {
    required this.accountCurrent,
    required this.policyReason,
  });
  static Future<UploadQueue> forAccount(CloudBoxApi api) async {
    final key = OfflineStore.accountKey(api.base.toString(), api.user);
    final pending = _instances.putIfAbsent(key, () async {
      final dir = await getApplicationSupportDirectory();
      final queue = UploadQueue(
        api,
        File('${dir.path}/upload-queue/$key/jobs.json'),
        accountCurrent: () async {
          final account = await Storage.load();
          return account != null &&
              account.user == api.user &&
              CloudBoxApi.normalizeServer(account.server) == api.base;
        },
        policyReason: (job) async =>
            (await TransferPolicy.load()).currentReason(
              size: job.size,
              video: RegExp(
                r'\.(mp4|mkv|mov|webm|avi)$',
                caseSensitive: false,
              ).hasMatch(job.name),
              overrideNetwork: job.overrideNetwork,
            ),
      );
      await queue.initialize();
      return queue;
    });
    try {
      return await pending;
    } catch (_) {
      if (identical(_instances[key], pending)) _instances.remove(key);
      rethrow;
    }
  }

  Future<void> initialize() async {
    if (await journal.exists()) {
      for (final value in jsonDecode(await journal.readAsString()) as List) {
        final job = UploadJob.fromJson(Map<String, dynamic>.from(value));
        if (job.state == 'running' || job.state == 'queued') {
          job.state = 'paused';
          job.detail = 'Приложение было закрыто. Продолжите передачу.';
        }
        jobs.add(job);
      }
    }
  }

  Future<void> _persist() {
    if (_closed) return Future.value();
    final data = jsonEncode(jobs.map((e) => e.toJson()).toList());
    final next = _writes.catchError((_) {}).then((_) async {
      await journal.parent.create(recursive: true);
      final temporary = File('${journal.path}.part');
      await temporary.writeAsString(data, flush: true);
      await temporary.rename(journal.path);
    });
    _writes = next;
    notifyListeners();
    return next;
  }

  Future<void> enqueue(File file, String name, String? parent) async {
    final stat = await file.stat();
    final job = UploadJob(
      '${DateTime.now().microsecondsSinceEpoch}-${jobs.length}',
      name,
      file.path,
      parent,
      stat.size,
      stat.modified.millisecondsSinceEpoch,
    );
    jobs.add(job);
    await _persist();
    unawaited(run());
  }

  Future<void> pause(UploadJob job) async {
    if (job.state == 'running' || job.state == 'queued') {
      job.state = 'paused';
      job.detail = 'Приостановлено пользователем';
      await _persist();
    }
  }

  Future<void> cancel(UploadJob job) async {
    job.state = 'cancelled';
    job.detail = 'Отменено';
    await _persist();
    // The active writer checks the flag after the current chunk before completing.
    await _active;
    if (job.session.isNotEmpty && await accountCurrent()) {
      try {
        await api.cancelUpload(job.session);
      } catch (_) {
        job.detail =
            'Отменено локально; очистка серверной сессии не подтверждена';
        await _persist();
      }
    }
  }

  Future<void> retry(UploadJob job, {bool overrideNetwork = false}) async {
    if (!['paused', 'failed', 'waiting'].contains(job.state)) return;
    await _active;
    if (_closed) return;
    job.overrideNetwork = overrideNetwork;
    job.state = 'queued';
    job.detail = '';
    await _persist();
    unawaited(run());
  }

  Future<void> run() async {
    if (_active != null || _closed) return;
    lastError = null;
    final done = Completer<void>();
    _active = done.future;
    try {
      for (final job in jobs.toList()) {
        if (job.state != 'queued' || _closed) continue;
        try {
          if (!await accountCurrent()) throw _TransferStopped();
          final reason = await policyReason(job);
          if (reason != null) {
            job.state = 'waiting';
            job.detail = reason;
            await _persist();
            continue;
          }
          final file = File(job.path);
          final stat = await file.stat();
          if (stat.size != job.size ||
              stat.modified.millisecondsSinceEpoch != job.modified) {
            throw const FileSystemException(
              'Исходный файл изменился или недоступен',
            );
          }
          job.state = 'running';
          job.detail = '';
          await _persist();
          Future<void> checkpoint() async {
            if (_closed || job.state != 'running' || !await accountCurrent()) {
              throw _TransferStopped();
            }
            final reason = await policyReason(job);
            if (reason != null) {
              job.state = 'waiting';
              job.detail = reason;
              throw _TransferStopped();
            }
          }

          final source = await file.open();
          try {
            await api.upload(
              parent: job.parent,
              name: job.name,
              size: job.size,
              forceResumable: job.size > 0,
              resumeId: job.session.isEmpty ? null : job.session,
              onSession: (id) async {
                job.session = id;
                await _persist();
              },
              checkpoint: checkpoint,
              read: (offset, length) async {
                await checkpoint();
                await source.setPosition(offset);
                return Uint8List.fromList(await source.read(length));
              },
              onProgress: (value) {
                job.progress = value;
                notifyListeners();
              },
            );
          } finally {
            await source.close();
          }
          job.state = 'completed';
          job.progress = 1;
          job.detail = 'Загружено';
        } on _TransferStopped {
          if (job.state == 'running' || job.state == 'queued') {
            job.state = 'paused';
            job.detail = 'Аккаунт изменился или передача остановлена';
          }
        } on ApiException catch (e) {
          job.state = 'failed';
          job.detail = e.status == 507
              ? 'Недостаточно места на сервере'
              : e.status == 404 && job.session.isNotEmpty
              ? 'Сессия недоступна. Проверьте файл на сервере: повтор с новой сессией может создать дубликат.'
              : e.message;
        } catch (_) {
          job.state = 'failed';
          job.detail = 'Не удалось продолжить: проверьте сеть и доступ к исходному файлу';
        }
        await _persist();
      }
    } catch (_) {
      // Do not send another chunk when the durable journal cannot be written.
      lastError = 'Не удалось сохранить очередь. Проверьте свободное место на устройстве.';
      for (final job in jobs) {
        if (job.state == 'queued' || job.state == 'running') {
          job.state = 'paused';
          job.detail = lastError!;
        }
      }
      notifyListeners();
    } finally {
      _active = null;
      done.complete();
      if (!_closed &&
          lastError == null &&
          jobs.any((job) => job.state == 'queued')) {
        unawaited(run());
      }
    }
  }

  Future<void> closeForSignOut() async {
    _closed = true; // Every active writer checks before another chunk/complete.
    try {
      await _writes;
    } catch (_) {
      // A full or unavailable journal must not prevent local sign-out.
    } finally {
      try {
        if (await journal.exists()) await journal.delete();
      } catch (_) {
        // Credentials are already cleared; this account's journal stays isolated.
      }
    }
  }

  static Future<void> clearAccount(CloudBoxApi api) async {
    final key = OfflineStore.accountKey(api.base.toString(), api.user);
    final pending = _instances.remove(key);
    try {
      if (pending != null) await (await pending).closeForSignOut();
    } catch (_) {
      // Failed/corrupt initialization must not be cached or retried during logout.
    } finally {
      try {
        final dir = await getApplicationSupportDirectory();
        final journal = File('${dir.path}/upload-queue/$key/jobs.json');
        if (await journal.exists()) await journal.delete();
      } catch (_) {}
    }
  }
}
