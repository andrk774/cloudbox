import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:isolate';

import 'package:flutter/foundation.dart';
import 'package:path_provider/path_provider.dart';

import 'api.dart';
import 'archive_engine.dart';
import 'offline.dart';
import 'storage.dart';

class ArchiveJob {
  final String id, title;
  String status = 'running', detail = '';
  double? progress;
  final List<String> results = [];
  final Completer<void> abort = Completer<void>();
  bool get cancelled => abort.isCompleted;
  ArchiveJob(this.id, this.title);
  Map<String, dynamic> toJson() => {
    'id': id,
    'title': title,
    'status': status,
    'detail': detail,
    'results': results,
  };
}

class ArchiveOperations extends ChangeNotifier {
  final CloudBoxApi api;
  final Directory directory;
  final jobs = <ArchiveJob>[];
  static final _instances = <String, Future<ArchiveOperations>>{};
  Future<void> _writes = Future.value();
  Future<void>? _active;
  bool _closed = false;
  ArchiveOperations(this.api, this.directory);
  Directory get files => Directory('${directory.path}/files');

  static Future<ArchiveOperations> forAccount(CloudBoxApi api) {
    final key = OfflineStore.accountKey(api.base.toString(), api.user);
    return _instances.putIfAbsent(key, () async {
      final support = await getApplicationSupportDirectory();
      final center = ArchiveOperations(
        api,
        Directory('${support.path}/archive-operations/$key'),
      );
      await center.initialize();
      return center;
    });
  }

  static Future<void> clearAccount(CloudBoxApi api) async {
    final key = OfflineStore.accountKey(api.base.toString(), api.user);
    final center = await forAccount(api);
    center._closed = true;
    for (final job in center.jobs) {
      center.cancel(job);
    }
    await center._active;
    await center._writes;
    if (await center.directory.exists()) {
      await center.directory.delete(recursive: true);
    }
    _instances.remove(key);
  }

  Future<void> initialize() async {
    await files.create(recursive: true);
    final history = File('${directory.path}/history.json');
    if (await history.exists()) {
      try {
        for (final item
            in (jsonDecode(await history.readAsString()) as List).take(100)) {
          final job = ArchiveJob(item['id'], item['title']);
          job.status = item['status'];
          job.detail = item['detail'];
          job.results.addAll((item['results'] as List? ?? []).cast<String>());
          if (job.status == 'running') {
            job.status = 'interrupted';
            job.detail = 'Приложение закрылось до завершения. Повторите операцию; готовые файлы сохранены.';
          }
          jobs.add(job);
        }
      } catch (_) {
        /* A damaged journal does not prevent access to existing files. */
      }
    }
    // Staging data is never offered as a completed download.
    final staging = Directory('${directory.path}/staging');
    if (await staging.exists()) await staging.delete(recursive: true);
    await _persist();
  }

  Future<void> _persist() {
    if (_closed) return Future.value();
    final data = jsonEncode(jobs.take(100).map((e) => e.toJson()).toList());
    final next = _writes.then((_) async {
      await directory.create(recursive: true);
      final pending = File('${directory.path}/history.json.part');
      await pending.writeAsString(data, flush: true);
      await pending.rename('${directory.path}/history.json');
    });
    _writes = next.catchError((Object _) {});
    return next;
  }

  void changed() {
    notifyListeners();
  }

  void cancel(ArchiveJob job) {
    if (job.status == 'running' && !job.cancelled) {
      job.abort.complete();
      job.detail = 'Отмена…';
      changed();
    }
  }

  Future<void> _check(ArchiveJob job) async {
    if (_closed || job.cancelled) throw StateError('Операция отменена');
    final account = await Storage.load();
    if (account == null ||
        account.user != api.user ||
        CloudBoxApi.normalizeServer(account.server) != api.base) {
      throw StateError('Аккаунт изменился');
    }
  }

  Future<void> run(
    String title,
    Future<void> Function(ArchiveJob, Directory) action,
  ) async {
    if (_active != null || _closed) {
      throw StateError(
        'Дождитесь завершения текущей операции или отмените её.',
      );
    }
    final job = ArchiveJob(
      DateTime.now().microsecondsSinceEpoch.toString(),
      title,
    );
    jobs.insert(0, job);
    changed();
    final stage = Directory('${directory.path}/staging/${job.id}');
    final done = Completer<void>();
    _active = done.future;
    try {
      await _persist();
      await _check(job);
      await stage.create(recursive: true);
      await action(job, stage);
      await _check(job);
      job.status = 'completed';
      job.progress = 1;
      if (job.detail.isEmpty) job.detail = 'Готово. Целостность проверена.';
    } catch (e) {
      job.status = job.cancelled || _closed ? 'cancelled' : 'failed';
      job.detail =
          '${job.status == 'cancelled' ? 'Операция отменена' : e.toString()}${job.results.isEmpty ? '' : '\nУже сохранено файлов: ${job.results.length}.'}';
    } finally {
      try {
        if (await stage.exists()) await stage.delete(recursive: true);
        await _persist();
      } finally {
        changed();
        _active = null;
        done.complete();
      }
    }
  }

  Future<List<Map<String, dynamic>>> worker(
    Map<String, dynamic> request, {
    ArchiveJob? job,
  }) async {
    final port = ReceivePort();
    final finished = Completer<void>();
    final result = Completer<List<Map<String, dynamic>>>();
    final isolate = await Isolate.spawn(
      archiveWorker,
      {...request, 'port': port.sendPort},
      onExit: port.sendPort,
      onError: port.sendPort,
      errorsAreFatal: true,
    );
    final sub = port.listen((dynamic event) {
      if (event is! Map) {
        if (!result.isCompleted) {
          result.completeError(
            StateError(
              'Обработка ZIP прервана: ${event ?? "процесс завершён"}',
            ),
          );
        }
        return;
      }
      final msg = event;
      if (msg.containsKey('progress') && job != null) {
        job.progress = (msg['progress'] as num).toDouble();
        changed();
      }
      if (msg.containsKey('result') && !result.isCompleted) {
        result.complete((msg['result'] as List).cast<Map<String, dynamic>>());
      }
      if (msg.containsKey('error') && !result.isCompleted) {
        result.completeError(StateError(msg['error']));
      }
    });
    if (job != null) {
      Future.any([job.abort.future, finished.future]).then((_) {
        if (!result.isCompleted) {
          isolate.kill(priority: Isolate.immediate);
          result.completeError(StateError('Операция отменена'));
        }
      });
    }
    try {
      return await result.future;
    } finally {
      finished.complete();
      isolate.kill(priority: Isolate.immediate);
      await sub.cancel();
      port.close();
    }
  }

  Future<List<Map<String, dynamic>>> inspect(String path) =>
      worker({'mode': 'inspect', 'path': path});

  Future<void> _commit(
    ArchiveJob job,
    List<Map<String, dynamic>> staged,
    String folder,
    String collision,
  ) async {
    var skipped = 0;
    for (final item in staged) {
      await _check(job);
      final relative = safeArchivePath(
        '${folder.isEmpty ? '' : '$folder/'}${item['name']}',
      );
      var dest = File('${files.path}/$relative');
      // All ancestor paths must be real directories in the private workspace.
      var parent = dest.parent;
      while (parent.path.length >= files.path.length) {
        final type = await FileSystemEntity.type(
          parent.path,
          followLinks: false,
        );
        if (type != FileSystemEntityType.notFound &&
            type != FileSystemEntityType.directory) {
          throw StateError('Путь занят файлом или ссылкой: $relative');
        }
        if (parent.path == files.path) break;
        parent = parent.parent;
      }
      var type = await FileSystemEntity.type(dest.path, followLinks: false);
      if (type != FileSystemEntityType.notFound) {
        if (collision == 'skip') {
          skipped++;
          continue;
        }
        if (collision == 'both') {
          final original = dest;
          var i = 2;
          do {
            dest = File(
              '${original.parent.path}/${numberedName(original.uri.pathSegments.last, i++)}',
            );
            type = await FileSystemEntity.type(dest.path, followLinks: false);
          } while (type != FileSystemEntityType.notFound);
        } else if (type != FileSystemEntityType.file) {
          throw StateError('Нельзя заменить папку или ссылку: $relative');
        }
      }
      await dest.parent.create(recursive: true);
      // Android's rename atomically replaces a regular file on the same volume.
      await File(item['path']).rename(dest.path);
      job.results.add(dest.path.substring(files.path.length + 1));
      await _persist();
    }
    job.detail =
        'Сохранено: ${job.results.length}. Пропущено: $skipped. Целостность проверена.';
  }

  Future<void> create(
    List<Map<String, dynamic>> sources,
    String name,
    String collision,
  ) => run('Создание ZIP: $name', (job, stage) async {
    final output = await worker({
      'mode': 'create',
      'sources': sources,
      'stage': stage.path,
      'collision': collision,
    }, job: job);
    output.single['name'] = safeArchivePath(
      name.toLowerCase().endsWith('.zip') ? name : '$name.zip',
    );
    await _commit(job, output, '', collision);
    job.detail +=
        ' В архиве файлов: ${output.single['included']}; совпадений имён пропущено/заменено: ${output.single['skipped']}.';
  });
  Future<void> extract(
    String path,
    Set<String> names,
    String folder,
    String collision,
  ) => run('Извлечение ZIP', (job, stage) async {
    final output = await worker({
      'mode': 'extract',
      'path': path,
      'selected': names.toList(),
      'stage': stage.path,
    }, job: job);
    await _commit(job, output, safeArchivePath(folder), collision);
  });
  Future<void> download(
    Node node, {
    bool zip = false,
  }) => run('${zip ? 'Выгрузка ZIP' : 'Скачивание'}: ${node.name}', (
    job,
    stage,
  ) async {
    var lastUpdate = DateTime.fromMillisecondsSinceEpoch(0);
    void progress(int done, int total) {
      final now = DateTime.now();
      if (done != total && now.difference(lastUpdate).inMilliseconds < 100) {
        return;
      }
      lastUpdate = now;
      job.progress = total == 0 ? 0 : done / total;
      changed();
    }

    final bytes = zip
        ? (await api.downloadZip(
            node.id,
            abortTrigger: job.abort.future,
            onProgress: progress,
          )).bytes
        : await api.download(
            node.id,
            abortTrigger: job.abort.future,
            onProgress: progress,
          );
    final part = File('${stage.path}/download.part');
    final sink = await part.open(mode: FileMode.write);
    try {
      await for (final chunk in bytes) {
        if (job.cancelled || _closed) throw StateError('Операция отменена');
        await sink.writeFrom(chunk);
      }
      await sink.flush();
    } finally {
      await sink.close();
    }
    await _check(job);
    await _commit(
      job,
      [
        {
          'name': safeArchivePath(node.name + (zip ? '.zip' : '')),
          'path': part.path,
        },
      ],
      '',
      'both',
    );
    job.detail =
        'Скачивание завершено. SHA-256 совпала${zip ? '; полнота ZIP подтверждена сервером' : ''}.';
  });
}
