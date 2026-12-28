import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:cloudbox/api.dart';
import 'package:cloudbox/upload_queue.dart';
import 'package:cloudbox/local_sign_out.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

http.Response json(Object body, [int status = 200]) => http.Response.bytes(
  utf8.encode(jsonEncode(body)),
  status,
  headers: {'content-type': 'application/json'},
);

Future<void> until(bool Function() condition) async {
  final deadline = DateTime.now().add(const Duration(seconds: 5));
  while (!condition()) {
    if (DateTime.now().isAfter(deadline)) {
      fail('Queue did not reach expected state');
    }
    await Future<void>.delayed(const Duration(milliseconds: 5));
  }
  await Future<void>.delayed(const Duration(milliseconds: 25));
}

void main() {
  late Directory temp;
  late File source, journal;
  setUp(() async {
    temp = await Directory.systemTemp.createTemp('cloudbox-queue-');
    source = await File('${temp.path}/note.txt').writeAsString('test');
    journal = File('${temp.path}/queue/jobs.json');
  });
  tearDown(() async => temp.delete(recursive: true));

  test(
    'journal write failure after session creation sends no file chunks',
    () async {
      final requests = <String>[];
      final api = CloudBoxApi(
        'https://c',
        'user',
        'p',
        client: MockClient((r) async {
          requests.add('${r.method} ${r.url.path}');
          // Simulate an unavailable atomic-journal destination before the first chunk.
          await Directory('${journal.path}.part').create();
          return json({'id': 'session', 'received': 0});
        }),
      );
      final queue = UploadQueue(
        api,
        journal,
        accountCurrent: () async => true,
        policyReason: (_) async => null,
      );
      await queue.enqueue(source, 'note.txt', null);
      await until(() => queue.lastError != null);
      expect(requests, ['POST /api/uploads']);
      expect(queue.jobs.single.progress, 0);
      expect(queue.lastError, contains('очередь'));
      var signedIn = true;
      var finalCleanup = false;
      await localSignOut(
        clearCredentials: () async {
          signedIn = false;
        },
        cleanup: [
          queue.closeForSignOut,
          () async {
            throw const FileSystemException('disk full');
          },
          () async {
            finalCleanup = true;
          },
        ],
      );
      expect(signedIn, isFalse);
      expect(finalCleanup, isTrue);
      await queue.run();
      expect(requests, [
        'POST /api/uploads',
      ], reason: 'closed queue cannot restart after logout');
      api.close();
    },
  );

  test(
    'interrupted persisted upload reopens paused with the same session',
    () async {
      final info = await source.stat();
      final deadJob =
          UploadJob(
              'stable-id',
              'note.txt',
              source.path,
              null,
              info.size,
              info.modified.millisecondsSinceEpoch,
            )
            ..session = 'existing-session'
            ..state = 'running'
            ..progress = .5;
      await journal.parent.create(recursive: true);
      await journal.writeAsString(jsonEncode([deadJob.toJson()]));
      var calls = 0;
      final api = CloudBoxApi(
        'https://c',
        'user',
        'p',
        client: MockClient((_) async {
          calls++;
          return json({});
        }),
      );
      final queue = UploadQueue(
        api,
        journal,
        accountCurrent: () async => true,
        policyReason: (_) async => null,
      );
      await queue.initialize();
      await queue.run();
      expect(queue.jobs.single.state, 'paused');
      expect(queue.jobs.single.id, 'stable-id');
      expect(queue.jobs.single.session, 'existing-session');
      expect(calls, 0);
      api.close();
    },
  );

  test(
    'pause, reopen and resume use one server session without resending bytes',
    () async {
      final requests = <String>[];
      final uploading = Completer<void>(), release = Completer<void>();
      var received = 0;
      final api = CloudBoxApi(
        'https://c',
        'user',
        'password',
        client: MockClient((r) async {
          requests.add('${r.method} ${r.url.path}');
          if (r.method == 'POST' && r.url.path == '/api/uploads') {
            return json({'id': 'session', 'received': 0});
          }
          if (r.method == 'PUT') {
            expect(r.bodyBytes, [116, 101, 115, 116]);
            expect(
              jsonDecode(await journal.readAsString())[0]['session'],
              'session',
            );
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
          throw StateError('Unexpected ${r.method} ${r.url}');
        }),
      );
      UploadQueue make() => UploadQueue(
        api,
        journal,
        accountCurrent: () async => true,
        policyReason: (_) async => null,
      );
      final queue = make();
      await queue.enqueue(source, 'note.txt', null);
      await uploading.future;
      await queue.pause(queue.jobs.single);
      release.complete();
      await until(() => queue.jobs.single.state == 'paused');
      final restored = make();
      await restored.initialize();
      expect(restored.jobs.single.session, 'session');
      expect(restored.jobs.single.state, 'paused');
      await restored.retry(restored.jobs.single);
      await until(() => restored.jobs.single.state == 'completed');
      await restored.run();
      expect(requests.where((r) => r == 'POST /api/uploads').length, 1);
      expect(requests.where((r) => r.startsWith('PUT ')).length, 1);
      expect(requests.where((r) => r.endsWith('/complete')).length, 1);
      api.close();
    },
  );

  test(
    'wait reason prevents network, cancelled task survives reopen',
    () async {
      var calls = 0;
      final api = CloudBoxApi(
        'https://c',
        'user',
        'p',
        client: MockClient((_) async {
          calls++;
          return json({});
        }),
      );
      final queue = UploadQueue(
        api,
        journal,
        accountCurrent: () async => true,
        policyReason: (_) async => 'Ожидание Wi-Fi',
      );
      await queue.enqueue(source, 'note.txt', null);
      await until(() => queue.jobs.single.state == 'waiting');
      expect(queue.jobs.single.detail, 'Ожидание Wi-Fi');
      await queue.cancel(queue.jobs.single);
      final restored = UploadQueue(
        api,
        journal,
        accountCurrent: () async => true,
        policyReason: (_) async => null,
      );
      await restored.initialize();
      await restored.run();
      expect(restored.jobs.single.state, 'cancelled');
      expect(calls, 0);
      api.close();
    },
  );

  test(
    'account change after chunk prevents complete and next queued upload',
    () async {
      var current = true;
      final paths = <String>[];
      final api = CloudBoxApi(
        'https://c',
        'user',
        'p',
        client: MockClient((r) async {
          paths.add(r.url.path);
          if (r.method == 'POST') return json({'id': 'session', 'received': 0});
          current = false;
          return json({'received': 4});
        }),
      );
      final queue = UploadQueue(
        api,
        journal,
        accountCurrent: () async => current,
        policyReason: (_) async => null,
      );
      await queue.enqueue(source, 'note.txt', null);
      await until(() => queue.jobs.single.state == 'paused');
      expect(paths.any((p) => p.endsWith('/complete')), isFalse);
      await queue.enqueue(source, 'other.txt', null);
      await until(() => queue.jobs.last.state == 'paused');
      expect(paths.length, 2);
      api.close();
    },
  );
}
