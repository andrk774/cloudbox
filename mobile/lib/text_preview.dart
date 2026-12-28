import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

class TextSlice {
  final String text;
  final int start, next;
  final bool more;
  TextSlice(this.text, this.start, this.next, this.more);
}

bool textPreviewSupported(String mime, String name) =>
    mime.startsWith('text/') ||
    RegExp(
      r'\.(txt|md|csv|log|json|xml|yaml|yml)$',
      caseSensitive: false,
    ).hasMatch(name);

Future<TextSlice> readTextSlice(
  File file,
  int start, {
  int limit = 64 * 1024,
}) async {
  if (start < 0 || limit < 8) throw ArgumentError('Invalid text range');
  final reader = await file.open();
  try {
    final length = await reader.length();
    final prefix = await reader.read(4);
    final little = prefix.length >= 2 && prefix[0] == 255 && prefix[1] == 254;
    final big = prefix.length >= 2 && prefix[0] == 254 && prefix[1] == 255;
    final utf8bom =
        prefix.length >= 3 &&
        prefix[0] == 239 &&
        prefix[1] == 187 &&
        prefix[2] == 191;
    final offset = start == 0
        ? (little || big
              ? 2
              : utf8bom
              ? 3
              : 0)
        : start;
    if ((little || big) && (length - 2).isOdd) {
      throw const FormatException('Неполный символ UTF-16');
    }
    await reader.setPosition(offset);
    final bytes = await reader.read(limit + 4);
    var count = bytes.length < limit ? bytes.length : limit;
    late String text;
    if (little || big) {
      count -= count % 2;
      final data = ByteData.sublistView(bytes);
      if (count >= 2 && offset + count < length) {
        final last = data.getUint16(
          count - 2,
          little ? Endian.little : Endian.big,
        );
        if (last >= 0xd800 && last <= 0xdbff) count -= 2;
      }
      text = String.fromCharCodes([
        for (var i = 0; i < count; i += 2)
          data.getUint16(i, little ? Endian.little : Endian.big),
      ]);
    } else {
      // Avoid cutting a UTF-8 code point between slices.
      if (offset + count < length) {
        while (count > 0 &&
            count < bytes.length &&
            bytes[count] & 0xc0 == 0x80) {
          count--;
        }
      }
      try {
        text = utf8.decode(bytes.sublist(0, count));
      } on FormatException {
        throw const FormatException(
          'Кодировка не UTF-8/UTF-16. Откройте файл во внешнем редакторе.',
        );
      }
    }
    if (text.runes.any(
      (c) => c == 0 || c < 32 && ![9, 10, 12, 13].contains(c),
    )) {
      throw const FormatException('Бинарный файл не отображается как текст');
    }
    return TextSlice(text, start, offset + count, offset + count < length);
  } finally {
    await reader.close();
  }
}

/// Returns the page containing the first match, including a match spanning two
/// pages. Keeps only a bounded page and query tail in memory.
Future<int?> findTextPage(
  File file,
  String query, {
  int limit = 64 * 1024,
  Future<bool> Function()? isCurrent,
}) async {
  if (query.isEmpty || query.length > 512) return null;
  final needle = query.toLowerCase();
  var position = 0, previous = 0;
  var tail = '';
  while (true) {
    if (isCurrent != null && !await isCurrent()) return null;
    final page = await readTextSlice(file, position, limit: limit);
    if (isCurrent != null && !await isCurrent()) return null;
    final combined = tail + page.text.toLowerCase();
    final match = combined.indexOf(needle);
    if (match >= 0) return match < tail.length ? previous : page.start;
    if (!page.more) return null;
    final keep = needle.length - 1;
    tail = combined.substring(
      combined.length > keep ? combined.length - keep : 0,
    );
    previous = page.start;
    position = page.next;
  }
}
