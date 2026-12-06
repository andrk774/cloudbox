import 'dart:convert';
import 'dart:io';

import 'package:cloudbox/api.dart';
import 'package:cloudbox/archive_operations.dart';
import 'package:cloudbox/storage.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  late Directory root;
  late ArchiveOperations center;
  setUp(() async {
    FlutterSecureStorage.setMockInitialValues({
      'server': 'https://example.test',
      'user': 'alice',
      'password': 'test',
    });
    root = await Directory.systemTemp.createTemp('cloudbox-operations-');
    center = ArchiveOperations(
      CloudBoxApi('https://example.test', 'alice', 'test'),
      Directory('${root.path}/account'),
    );
    await center.initialize();
  });
  tearDown(() async => root.delete(recursive: true));

  test('worker success is not mistaken for early isolate exit and collision policies persist', () async {
    final source = File('${root.path}/source.txt')
      ..writeAsStringSync('content');
    final sources = [
      {'path': source.path, 'name': 'a.txt'},
    ];
    await center.create(sources, 'sample.zip', 'both');
    expect(center.jobs.first.status, 'completed');
    final rows = await center.inspect('${center.files.path}/sample.zip');
    expect(rows.single['name'], 'a.txt');
    await center.extract(
      '${center.files.path}/sample.zip',
      {'a.txt'},
      'result',
      'both',
    );
    expect(center.jobs.first.status, 'completed');
    await center.extract(
      '${center.files.path}/sample.zip',
      {'a.txt'},
      'result',
      'both',
    );
    expect(
      File('${center.files.path}/result/a (2).txt').readAsStringSync(),
      'content',
    );
    await center.extract(
      '${center.files.path}/sample.zip',
      {'a.txt'},
      'result',
      'skip',
    );
    expect(center.jobs.first.results, isEmpty);
    expect(center.jobs.first.detail, contains('Пропущено: 1'));
    File('${center.files.path}/result/a.txt').writeAsStringSync('old');
    await center.extract(
      '${center.files.path}/sample.zip',
      {'a.txt'},
      'result',
      'replace',
    );
    expect(
      File('${center.files.path}/result/a.txt').readAsStringSync(),
      'content',
    );
    final reopened = ArchiveOperations(center.api, center.directory);
    await reopened.initialize();
    expect(reopened.jobs.length, center.jobs.length);
    expect(reopened.jobs.first.status, 'completed');
  });

  test(
    'cancelled operation removes staging and does not claim success',
    () async {
      await center.run('cancel test', (job, stage) async {
        await File('${stage.path}/partial').writeAsString('partial');
        center.cancel(job);
      });
      expect(center.jobs.first.status, 'cancelled');
      expect(await center.files.list(recursive: true).length, 0);
      expect(
        await Directory('${center.directory.path}/staging').list().length,
        0,
      );
    },
  );

  test('account switch fails operation and restart marks unfinished work interrupted', () async {
    await center.run('switch test', (job, stage) async {
      await Storage.save(Account('https://example.test', 'bob', 'test'));
    });
    expect(center.jobs.first.status, 'failed');
    final saved = center.jobs.first.toJson()..['status'] = 'running';
    await File('${center.directory.path}/history.json')
        .writeAsString(jsonEncode([saved]));
    final staging = Directory('${center.directory.path}/staging/stale')
      ..createSync(recursive: true);
    File('${staging.path}/partial').writeAsStringSync('incomplete');
    final reopened = ArchiveOperations(center.api, center.directory);
    await reopened.initialize();
    expect(reopened.jobs.first.status, 'interrupted');
    expect(staging.existsSync(), false);
  });
}
