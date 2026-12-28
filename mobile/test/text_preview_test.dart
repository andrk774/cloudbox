import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:cloudbox/text_preview.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  late Directory temp;
  late File file;
  setUp(() async {
    temp = await Directory.systemTemp.createTemp('cloudbox-text-');
    file = File('${temp.path}/document.txt');
  });
  tearDown(() async => temp.delete(recursive: true));

  test(
    'UTF-8 slices preserve emoji and Cyrillic without missing bytes',
    () async {
      final original = List.filled(500, 'Привет🙂 ABC\n').join();
      await file.writeAsBytes([239, 187, 191, ...utf8.encode(original)]);
      var offset = 0;
      final actual = StringBuffer();
      while (true) {
        final page = await readTextSlice(file, offset, limit: 29);
        actual.write(page.text);
        expect(page.next, greaterThan(offset));
        if (!page.more) break;
        offset = page.next;
      }
      expect(actual.toString(), original);
    },
  );

  test('UTF-16 both byte orders preserve surrogate pairs', () async {
    final original = List.filled(40, 'А🙂Б\n').join();
    for (final endian in [Endian.little, Endian.big]) {
      final bytes = ByteData(2 + original.codeUnits.length * 2);
      bytes.setUint16(0, 0xfeff, endian);
      for (var i = 0; i < original.codeUnits.length; i++) {
        bytes.setUint16(2 + i * 2, original.codeUnits[i], endian);
      }
      await file.writeAsBytes(bytes.buffer.asUint8List());
      var offset = 0;
      final actual = StringBuffer();
      while (true) {
        final page = await readTextSlice(file, offset, limit: 10);
        actual.write(page.text);
        if (!page.more) break;
        offset = page.next;
      }
      expect(actual.toString(), original);
    }
  });

  test('search finds a query spanning a page after the first MiB', () async {
    await file.writeAsString('${'x' * (1024 * 1024 + 29)}needle more');
    final found = await findTextPage(file, 'NEEDLE', limit: 32);
    expect(found, 1024 * 1024);
    expect(await findTextPage(file, 'absent'), isNull);
    var calls = 0;
    expect(
      await findTextPage(file, 'needle', isCurrent: () async => ++calls < 4),
      isNull,
    );
    expect(calls, 4);
  });

  test(
    'empty, binary and incomplete encoding have distinct outcomes',
    () async {
      await file.writeAsBytes([]);
      expect((await readTextSlice(file, 0)).text, '');
      await file.writeAsBytes([0, 1, 2]);
      await expectLater(readTextSlice(file, 0), throwsFormatException);
      await file.writeAsBytes([255, 254, 65]);
      await expectLater(readTextSlice(file, 0), throwsFormatException);
    },
  );
}
