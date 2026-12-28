import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:cloudbox/api.dart';
import 'package:cloudbox/upload_queue.dart';
import 'package:cloudbox/upload_journal.dart';
import 'package:cloudbox/local_sign_out.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:sqflite_common_ffi/sqflite_ffi.dart';

http.Response json(Object body, [int status = 200]) => http.Response.bytes(
  utf8.encode(jsonEncode(body)),
  status,
  headers: {'content-type': 'application/json'},
);
Future<void> until(bool Function() test) async {
  final end = DateTime.now().add(const Duration(seconds: 5));
  while (!test()) {
    if (DateTime.now().isAfter(end)) fail('Timed out');
    await Future<void>.delayed(const Duration(milliseconds: 10));
  }
}

void main() {
  late Directory temp;
  late File source, journal;
  final queues = <UploadQueue>[], stores = <UploadJournal>[];
  setUp(() async {
    sqfliteFfiInit();
    databaseFactory = databaseFactoryFfi;
    temp = await Directory.systemTemp.createTemp('cloudbox-queue-');
    source = await File('${temp.path}/note.txt').writeAsString('test');
    journal = File('${temp.path}/queue/jobs.json');
  });
  tearDown(() async {
    for (final q in queues) {
      await q.closeWorker();
    }
    queues.clear();
    for (final s in stores) {
      if (s.db.isOpen) await s.close();
    }
    stores.clear();
    await temp.delete(recursive: true);
  });
  UploadQueue make(
    CloudBoxApi api, {
    Future<bool> Function()? current,
    Future<String?> Function(UploadJob)? policy,
  }) {
    final q = UploadQueue(
      api,
      journal,
      accountCurrent: current ?? () async => true,
      policyReason: policy ?? (_) async => null,
    );
    queues.add(q);
    return q;
  }

  Future<UploadJournal> store() async {
    final s = await UploadJournal.open(journal);
    stores.add(s);
    return s;
  }

  test(
    'write failure before first chunk stops transfer and cannot block sign out',
    () async {
      final calls = <String>[];
      final s = await store();
      final api = CloudBoxApi(
        'https://c',
        'user',
        'p',
        client: MockClient((r) async {
          calls.add('${r.method} ${r.url.path}');
          await s.db.execute(
            "CREATE TRIGGER reject_write BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT, 'disk full'); END",
          );
          return json({'id': 'session', 'received': 0});
        }),
      );
      final q = make(api);
      await q.enqueue(source, 'note.txt', null);
      await until(() => q.lastError != null);
      expect(calls, ['POST /api/uploads']);
      expect(q.lastError, contains('очередь'));
      var signedIn = true, cleaned = false;
      await localSignOut(
        clearCredentials: () async {
          signedIn = false;
        },
        cleanup: [
          q.closeForSignOut,
          () async {
            throw const FileSystemException('disk full');
          },
          () async {
            cleaned = true;
          },
        ],
      );
      expect(signedIn, isFalse);
      expect(cleaned, isTrue);
      await q.run();
      expect(calls.length, 1);
      api.close();
    },
  );

  test('two engines share one session; UI pause prevents complete and resume skips received bytes', () async {
    final requests = <String>[];
    final uploading = Completer<void>(), release = Completer<void>();
    var received = 0;
    final api = CloudBoxApi(
      'https://c',
      'user',
      'p',
      client: MockClient((r) async {
        requests.add('${r.method} ${r.url.path}');
        if (r.method == 'POST' && r.url.path == '/api/uploads') {
          return json({'id': 'session', 'received': 0});
        }
        if (r.method == 'PUT') {
          expect(r.bodyBytes, [116, 101, 115, 116]);
          uploading.complete();
          await release.future;
          received = 4;
          return json({'received': 4});
        }
        if (r.method == 'GET') {
          return json({'id': 'session', 'received': received});
        }
        if (r.url.path.endsWith('/complete')) {
          return json({'id': 'file', 'name': 'note.txt', 'size': 4});
        }
        throw StateError('Unexpected request');
      }),
    );
    final first = make(api), second = make(api);
    await first.enqueue(source, 'note.txt', null);
    await uploading.future;
    await second.initialize();
    await second.run();
    expect(requests.where((e) => e == 'POST /api/uploads').length, 1);
    final s = await store();
    expect((await s.list()).single['session'], 'session');
    await second.pause(second.jobs.single);
    release.complete();
    await until(() => first.jobs.single.state == 'paused');
    expect(requests.any((e) => e.endsWith('/complete')), isFalse);
    await second.retry(second.jobs.single);
    await until(() => second.jobs.single.state == 'completed');
    expect(requests.where((e) => e == 'POST /api/uploads').length, 1);
    expect(requests.where((e) => e.startsWith('PUT ')).length, 1);
    expect(requests.where((e) => e.endsWith('/complete')).length, 1);
    api.close();
  });

  test('expired killed worker resumes existing session; stale worker cannot change completion', () async {
    final info = await source.stat(), s = await store();
    final job = UploadJob(
      'stable',
      'note.txt',
      source.path,
      null,
      info.size,
      info.modified.millisecondsSinceEpoch,
    )..session = 'existing';
    await s.add(job.toJson());
    await s.claim('dead-worker');
    await s.db.update('jobs', {'expires': 0});
    final calls = <String>[];
    final api = CloudBoxApi(
      'https://c',
      'user',
      'p',
      client: MockClient((r) async {
        calls.add('${r.method} ${r.url.path}');
        if (r.method == 'GET') return json({'id': 'existing', 'received': 4});
        return json({'id': 'file', 'name': 'note.txt', 'size': 4});
      }),
    );
    final q = make(api);
    await q.run();
    expect(q.jobs.single.state, 'completed');
    expect(calls, [
      'GET /api/uploads/existing',
      'POST /api/uploads/existing/complete',
    ]);
    expect(
      await s.checkpoint('stable', 'dead-worker', session: 'wrong'),
      isFalse,
    );
    await s.release('stable', 'dead-worker', 'failed', 'stale');
    expect((await s.list()).single['state'], 'completed');
    api.close();
  });

  test('waiting automatically retries but an explicit pause and cancellation survive restart', () async {
    var blocked = true, calls = 0;
    final api = CloudBoxApi(
      'https://c',
      'user',
      'p',
      client: MockClient((_) async {
        calls++;
        return json({});
      }),
    );
    final first = make(
      api,
      policy: (_) async => blocked ? 'Ожидание Wi-Fi' : null,
    );
    await first.enqueue(source, 'note.txt', null);
    await until(() => first.jobs.single.state == 'waiting');
    final second = make(api, policy: (_) async => 'Ожидание Wi-Fi');
    await second.run();
    expect(second.jobs.single.state, 'waiting');
    expect(calls, 0);
    await second.pause(second.jobs.single);
    blocked = false;
    await first.run();
    expect(first.jobs.single.state, 'paused');
    expect(calls, 0);
    await second.cancel(second.jobs.single);
    await first.refresh();
    await first.run();
    expect(first.jobs.single.state, 'cancelled');
    expect(calls, 0);
    api.close();
  });

  test(
    'account change after chunk prevents completion and another job',
    () async {
      var current = true;
      final calls = <String>[];
      final api = CloudBoxApi(
        'https://c',
        'user',
        'p',
        client: MockClient((r) async {
          calls.add(r.url.path);
          if (r.method == 'POST') return json({'id': 'session', 'received': 0});
          current = false;
          return json({'received': 4});
        }),
      );
      final q = make(api, current: () async => current);
      await q.enqueue(source, 'note.txt', null);
      await until(() => q.jobs.single.state == 'paused');
      expect(calls.any((p) => p.endsWith('/complete')), isFalse);
      await q.enqueue(source, 'other.txt', null);
      await q.run();
      expect(calls.length, 2);
      api.close();
    },
  );

  test('JSON migration happens once, preserves order/session and does not revive cancelled jobs', () async {
    final info = await source.stat();
    final one =
        UploadJob(
            'one',
            'note.txt',
            source.path,
            null,
            4,
            info.modified.millisecondsSinceEpoch,
          )
          ..session = 'same'
          ..state = 'running';
    final two = UploadJob(
      'two',
      'note.txt',
      source.path,
      null,
      4,
      info.modified.millisecondsSinceEpoch,
    )..state = 'cancelled';
    await journal.parent.create(recursive: true);
    await journal.writeAsString(jsonEncode([one.toJson(), two.toJson()]));
    final first = await store();
    expect((await first.list()).map((e) => e['id']), ['one', 'two']);
    expect((await first.list()).first['state'], 'queued');
    await first.control('one', 'paused');
    await journal.writeAsString('corrupt old snapshot');
    final second = await store();
    expect((await second.list()).first['session'], 'same');
    expect((await second.list()).first['state'], 'paused');
    expect((await second.list()).last['state'], 'cancelled');
  });

  test('quick pause and retry do not release an in-flight owner', () async {
    final info = await source.stat(), s = await store();
    await s.add(
      UploadJob(
        'one',
        'note.txt',
        source.path,
        null,
        4,
        info.modified.millisecondsSinceEpoch,
      ).toJson(),
    );
    await s.claim('old');
    await s.control('one', 'paused');
    await s.control('one', 'queued', overrideNetwork: true);
    expect(await s.claim('new'), isNull);
    expect(await s.checkpoint('one', 'old'), isFalse);
    await s.release('one', 'old', 'queued', '');
    expect((await s.claim('new'))!['overrideNetwork'], isTrue);
    await s.clear();
    expect(await s.checkpoint('one', 'new'), isFalse);
  });
  test('concurrent UI and worker transactions preserve all jobs and exclusive claims', () async {
    final first = await store(), second = await store();
    final info = await source.stat();
    await Future.wait(
      List.generate(
        20,
        (i) => (i.isEven ? first : second).add(
          UploadJob(
            '$i',
            'note.txt',
            source.path,
            null,
            4,
            info.modified.millisecondsSinceEpoch,
          ).toJson(),
        ),
      ),
    );
    expect((await first.list()).length, 20);
    final claims = await Future.wait([first.claim('a'), second.claim('b')]);
    expect(claims[0]!['id'], isNot(claims[1]!['id']));
    await Future.wait([
      first.control(claims[1]!['id'], 'paused'),
      second.control(claims[0]!['id'], 'cancelled'),
    ]);
    expect(await first.checkpoint(claims[0]!['id'], 'a'), isFalse);
    expect(await second.checkpoint(claims[1]!['id'], 'b'), isFalse);
  });
  test('enqueue while another worker completes preserves both jobs and single completions', () async {
    final completing = Completer<void>(), release = Completer<void>();
    var sessions = 0;
    final completed = <String>[];
    final api = CloudBoxApi(
      'https://c',
      'user',
      'p',
      client: MockClient((r) async {
        if (r.url.path == '/api/uploads') {
          return json({'id': 's${++sessions}', 'received': 4});
        }
        if (r.url.path.endsWith('/complete')) {
          if (r.url.path.contains('/s1/')) {
            completing.complete();
            await release.future;
          }
          completed.add(r.url.path);
          return json({
            'id': 'file${completed.length}',
            'name': 'note.txt',
            'size': 4,
          });
        }
        throw StateError('Unexpected request');
      }),
    );
    final first = make(api), second = make(api);
    await first.enqueue(source, 'first.txt', null);
    await completing.future;
    await second.enqueue(source, 'second.txt', null);
    await until(() => second.jobs.last.state == 'completed');
    release.complete();
    await until(() => first.jobs.every((job) => job.state == 'completed'));
    expect(first.jobs.map((job) => job.name), ['first.txt', 'second.txt']);
    expect(sessions, 2);
    expect(completed.toSet().length, 2);
    expect(completed.length, 2);
    api.close();
  });
  test(
    'empty files also get a durable server session instead of direct upload',
    () async {
      await source.writeAsBytes([]);
      final calls = <String>[];
      final api = CloudBoxApi(
        'https://c',
        'user',
        'p',
        client: MockClient((r) async {
          calls.add('${r.method} ${r.url.path}');
          if (r.url.path == '/api/uploads') {
            return json({'id': 'empty', 'received': 0});
          }
          return json({'id': 'file', 'name': 'empty.txt', 'size': 0});
        }),
      );
      final q = make(api);
      await q.enqueue(source, 'empty.txt', null);
      await until(() => q.jobs.single.state == 'completed');
      expect(calls, ['POST /api/uploads', 'POST /api/uploads/empty/complete']);
      api.close();
    },
  );
}
