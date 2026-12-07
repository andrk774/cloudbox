import 'dart:io';
import 'dart:typed_data';

import 'package:archive/archive_io.dart';
import 'package:cloudbox/archive_engine.dart';
import 'package:cloudbox/verified_download.dart';
import 'package:crypto/crypto.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  late Directory root;
  setUp(
    () async =>
        root = await Directory.systemTemp.createTemp('cloudbox-zip-test-'),
  );
  tearDown(() async => root.delete(recursive: true));
  void progress(int done, int total) {}
  File zip(List<ArchiveFile> files) {
    final archive = Archive();
    for (final file in files) {
      archive.add(file);
    }
    return File('${root.path}/input.zip')
      ..writeAsBytesSync(ZipEncoder().encode(archive));
  }

  test(
    'verified stream rejects truncation, overflow and same-length corruption',
    () async {
      final expected = [1, 2, 3, 4];
      final hash = sha256.convert(expected).toString();
      final bytes = await verifiedBytes(
        Stream.fromIterable([
          [1, 2],
          [3, 4],
        ]),
        size: 4,
        sha256Hex: hash,
      ).expand((v) => v).toList();
      expect(bytes, expected);
      for (final invalid in [
        [1, 2],
        [1, 2, 3, 5],
        [1, 2, 3, 4, 5],
      ]) {
        await expectLater(
          verifiedBytes(
            Stream.value(invalid),
            size: 4,
            sha256Hex: hash,
          ).drain<void>(),
          throwsA(isA<IntegrityException>()),
        );
      }
    },
  );

  test(
    'selective extraction verifies bytes and ignores unselected entries',
    () async {
      final input = zip([
        ArchiveFile('folder/a.txt', 3, [1, 2, 3]),
        ArchiveFile('b.txt', 2, [4, 5]),
      ]);
      final rows = inspectZip(input.path);
      expect(rows.map((e) => e['name']), ['folder/a.txt', 'b.txt']);
      final output = await extractZip(
        input.path,
        Directory('${root.path}/selected'),
        {'folder/a.txt'},
        progress,
      );
      expect(output, hasLength(1));
      expect(await File(output.single['path']).readAsBytes(), [1, 2, 3]);
      expect(output.single['sha256'], sha256.convert([1, 2, 3]).toString());
      expect(File('${root.path}/selected/b.txt').existsSync(), false);
      await expectLater(
        extractZip(input.path, Directory('${root.path}/missing'), {
          'missing.txt',
        }, progress),
        throwsFormatException,
      );
    },
  );

  test(
    'unsafe paths, case collisions and file-directory conflicts are rejected',
    () {
      for (final name in [
        '../outside',
        '/absolute',
        'a/../../bad',
        r'C:\bad',
        'a/CON.txt',
        'a/./b',
        'a//b',
      ]) {
        expect(
          () => inspectZip(
            zip([
              ArchiveFile(name, 1, [1]),
            ]).path,
          ),
          throwsFormatException,
          reason: name,
        );
      }
      expect(
        () => inspectZip(
          zip([
            ArchiveFile('A.txt', 1, [1]),
            ArchiveFile('a.txt', 1, [2]),
          ]).path,
        ),
        throwsFormatException,
      );
      expect(
        () => inspectZip(
          zip([
            ArchiveFile('A', 1, [1]),
            ArchiveFile('a/b.txt', 1, [2]),
          ]).path,
        ),
        throwsFormatException,
      );
    },
  );

  test(
    'damaged CRC fails extraction instead of returning completed files',
    () async {
      final input = zip([
        ArchiveFile('a.txt', 4, [1, 2, 3, 4]),
      ]);
      final data = input.readAsBytesSync();
      // Change CRC in both headers without changing compressed bytes.
      for (var i = 0; i < data.length - 20; i++) {
        if (data[i] == 0x50 &&
            data[i + 1] == 0x4b &&
            data[i + 2] == 3 &&
            data[i + 3] == 4) {
          data[i + 14] ^= 1;
        }
        if (data[i] == 0x50 &&
            data[i + 1] == 0x4b &&
            data[i + 2] == 1 &&
            data[i + 3] == 2) {
          data[i + 16] ^= 1;
        }
      }
      input.writeAsBytesSync(data);
      await expectLater(
        extractZip(input.path, Directory('${root.path}/corrupt'), {
          'a.txt',
        }, progress),
        throwsA(anything),
      );
    },
  );

  test('offline creation applies skip, replace and keep-both without changing sources', () async {
    final a = File('${root.path}/first')..writeAsStringSync('first');
    final b = File('${root.path}/second')..writeAsStringSync('second');
    final sources = [
      {'name': 'same.txt', 'path': a.path},
      {'name': 'same.txt', 'path': b.path},
    ];
    for (final mode in ['skip', 'replace', 'both']) {
      final output = await createZip(
        sources,
        Directory('${root.path}/$mode'),
        mode,
        progress,
      );
      final archive = ZipDecoder().decodeBytes(
        File(output.single['path']).readAsBytesSync(),
        verify: true,
      );
      expect(archive.length, mode == 'both' ? 2 : 1);
      expect(
        String.fromCharCodes(archive.first.content),
        mode == 'replace' ? 'second' : 'first',
      );
      if (mode == 'both') expect(archive.last.name, 'same (2).txt');
    }
    expect(a.readAsStringSync(), 'first');
    expect(b.readAsStringSync(), 'second');
  });
  test(
    'forged size, encryption and symbolic-link metadata are rejected',
    () async {
      File mutated(void Function(ByteData, int) change) {
        final input = zip([
          ArchiveFile('payload.txt', 65536, List.filled(65536, 65)),
        ]);
        final bytes = input.readAsBytesSync();
        final data = ByteData.sublistView(bytes);
        for (var i = 0; i < bytes.length - 46; i++) {
          if (data.getUint32(i, Endian.little) == 0x02014b50) change(data, i);
        }
        input.writeAsBytesSync(bytes);
        return input;
      }

      final encrypted = mutated(
        (d, i) => d.setUint16(
          i + 8,
          d.getUint16(i + 8, Endian.little) | 1,
          Endian.little,
        ),
      );
      expect(() => inspectZip(encrypted.path), throwsFormatException);
      final link = mutated(
        (d, i) => d.setUint32(i + 38, 0xa1ff << 16, Endian.little),
      );
      expect(() => inspectZip(link.path), throwsFormatException);
      final oversized = mutated(
        (d, i) => d.setUint32(i + 24, 1, Endian.little),
      );
      final stage = Directory('${root.path}/oversized');
      await expectLater(
        extractZip(oversized.path, stage, {'payload.txt'}, progress),
        throwsA(anything),
      );
      final partial = File('${stage.path}/payload.txt');
      if (partial.existsSync()) {
        expect(partial.lengthSync(), lessThanOrEqualTo(1));
      }
    },
  );
}
