import 'dart:io';

import 'package:cloudbox/api.dart';
import 'package:cloudbox/preview_download.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  late Directory root;
  setUp(() async {
    root = await Directory.systemTemp.createTemp('cloudbox-preview-test-');
  });
  tearDown(() async {
    await root.delete(recursive: true);
  });
  Node node() => Node(
    id: '../../escape',
    name: '../../../private.txt',
    isDir: false,
    size: 3,
    mime: 'text/plain',
    updatedAt: DateTime.now(),
  );
  test('complete preview uses private safe name and opens once', () async {
    var opened = 0;
    await openDownloadedPreview(
      node: node(),
      bytes: Stream.value([1, 2, 3]),
      directory: root,
      accountIsCurrent: () async => true,
      open: (p) async {
        opened++;
        expect(File(p).parent.path, root.path);
        expect(await File(p).readAsBytes(), [1, 2, 3]);
      },
    );
    expect(opened, 1);
    expect(await root.list().length, 1);
  });
  test(
    'truncated, oversized and failed streams never open partial bytes',
    () async {
      for (final bytes in [
        Stream.value([1]),
        Stream.value([1, 2, 3, 4]),
        Stream<List<int>>.error(const SocketException('offline')),
      ]) {
        await expectLater(
          openDownloadedPreview(
            node: node(),
            bytes: bytes,
            directory: root,
            accountIsCurrent: () async => true,
            open: (_) async => fail('partial opened'),
          ),
          throwsA(anything),
        );
        expect(await root.list().length, 0);
      }
    },
  );
  test('logout during download cancels before external viewer', () async {
    var current = true;
    Stream<List<int>> bytes() async* {
      yield [1];
      current = false;
      yield [2, 3];
    }

    await expectLater(
      openDownloadedPreview(
        node: node(),
        bytes: bytes(),
        directory: root,
        accountIsCurrent: () async => current,
        open: (_) async => fail('old account opened'),
      ),
      throwsA(isA<PreviewCancelled>()),
    );
    expect(await root.list().length, 0);
  });
  test('failed external viewer cleans completed cache file', () async {
    await expectLater(
      openDownloadedPreview(
        node: node(),
        bytes: Stream.value([1, 2, 3]),
        directory: root,
        accountIsCurrent: () async => true,
        open: (_) async => throw const FileSystemException('no viewer'),
      ),
      throwsA(isA<FileSystemException>()),
    );
    expect(await root.list().length, 0);
  });
}
