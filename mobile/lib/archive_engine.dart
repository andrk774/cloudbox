import 'dart:io';
import 'dart:isolate';
import 'dart:typed_data';

import 'package:archive/archive_io.dart';
import 'package:crypto/crypto.dart';

const archiveByteLimit = 2 * 1024 * 1024 * 1024;
const archiveEntryLimit = 20000;

// Enforce the actual inflated byte count as well as the ZIP directory metadata.
// A forged uncompressed-size field must not fill the device before validation.
class _BoundedArchiveOutput extends OutputFileStream {
  final int maximum;
  _BoundedArchiveOutput(String path, this.maximum)
    : super.withFileHandle(FileHandle(path, mode: FileAccess.write));
  void _check(int count) {
    if (count < 0 || length + count > maximum) {
      throw const FormatException(
        'ZIP распаковывает больше данных, чем заявлено.',
      );
    }
  }

  @override
  void writeByte(int value) {
    _check(1);
    super.writeByte(value);
  }

  @override
  void writeBytes(List<int> bytes, {int? length}) {
    _check(length ?? bytes.length);
    super.writeBytes(bytes, length: length);
  }

  @override
  void writeRange(Uint8List bytes, int start, int end) {
    _check(end - start);
    super.writeRange(bytes, start, end);
  }
}

String safeArchivePath(String name) {
  final value = name.endsWith('/') ? name.substring(0, name.length - 1) : name;
  final parts = value.split('/');
  if (value.isEmpty ||
      value.length > 1024 ||
      parts.length > 128 ||
      parts.any(
        (p) =>
            p.isEmpty ||
            p == '.' ||
            p == '..' ||
            p.endsWith('.') ||
            p.endsWith(' ') ||
            RegExp(r'[\\:\x00-\x1f]').hasMatch(p) ||
            RegExp(
              r'^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(\.|$)',
              caseSensitive: false,
            ).hasMatch(p),
      )) {
    throw FormatException('Небезопасный путь в ZIP: $name');
  }
  return value;
}

/// Inspect central-directory metadata before any payload can be inflated.
List<Map<String, dynamic>> inspectZip(String filename) {
  final input = InputFileStream(filename);
  try {
    final directory = ZipDirectory();
    final rows = <Map<String, dynamic>>[];
    final names = <String>{};
    var size = 0;
    for (final h in directory.headers(input, verify: true, files: false)) {
      if (rows.length >= archiveEntryLimit) {
        throw const FormatException('В ZIP более 20 000 объектов.');
      }
      final name = safeArchivePath(h.filename);
      if (!names.add(name.toLowerCase())) {
        throw FormatException('Повторяющийся путь в ZIP: $name');
      }
      final type = (h.externalFileAttributes >> 16) & 0xf000;
      if (type != 0 && type != 0x4000 && type != 0x8000) {
        throw FormatException(
          'Ссылки и специальные файлы не извлекаются: $name',
        );
      }
      if (h.generalPurposeBitFlag & 1 != 0) {
        throw const FormatException('ZIP с паролем пока не поддерживается.');
      }
      if (h.diskNumberStart != 0) {
        throw const FormatException('Многотомный ZIP пока не поддерживается.');
      }
      size += h.uncompressedSize;
      if (h.uncompressedSize < 0 ||
          h.uncompressedSize > archiveByteLimit ||
          size > archiveByteLimit) {
        throw const FormatException('Распакованный архив превышает 2 ГБ.');
      }
      rows.add({
        'name': name,
        'size': h.uncompressedSize,
        'directory': h.filename.endsWith('/') || type == 0x4000,
      });
    }
    if (directory.filePosition < 0) {
      throw const FormatException('ZIP повреждён: отсутствует оглавление.');
    }
    if (directory.numberOfThisDisk != 0 ||
        directory.diskWithTheStartOfTheCentralDirectory != 0) {
      throw const FormatException('Многотомный ZIP пока не поддерживается.');
    }
    // A file must not also be the parent directory of another entry.
    final files = rows
        .where((e) => e['directory'] == false)
        .map((e) => (e['name'] as String).toLowerCase())
        .toSet();
    for (final row in rows) {
      final parts = (row['name'] as String).split('/');
      for (var i = 1; i < parts.length; i++) {
        if (files.contains(parts.take(i).join('/').toLowerCase())) {
          throw const FormatException('В ZIP конфликт файла и папки.');
        }
      }
    }
    return rows;
  } finally {
    input.closeSync();
  }
}

Future<String> fileSHA256(File file) async =>
    (await sha256.bind(file.openRead()).first).toString();

/// All extraction happens in a unique staging directory. The UI isolate commits
/// verified files only when the operation and account are still active.
Future<List<Map<String, dynamic>>> extractZip(
  String filename,
  Directory stage,
  Set<String> selected,
  void Function(int, int) progress,
) async {
  final rows = inspectZip(filename);
  final available = rows.map((e) => e['name']).toSet();
  if (selected.isEmpty || !available.containsAll(selected)) {
    throw const FormatException('Выберите файлы из текущего ZIP.');
  }
  final input = InputFileStream(filename);
  try {
    final archive = ZipDecoder().decodeStream(
      input,
      verify: true,
      throwOnError: true,
    );
    final out = <Map<String, dynamic>>[];
    var done = 0;
    for (final entry in archive) {
      final name = safeArchivePath(entry.name);
      if (!selected.contains(name)) continue;
      if (!entry.isFile) {
        progress(++done, selected.length);
        continue;
      }
      final file = File('${stage.path}/$name');
      file.parent.createSync(recursive: true);
      final stream = _BoundedArchiveOutput(file.path, entry.size);
      try {
        entry.writeContent(stream);
      } finally {
        stream.closeSync();
      }
      if (file.lengthSync() != entry.size) {
        throw FormatException('Не совпадает размер: $name');
      }
      out.add({
        'name': name,
        'path': file.path,
        'size': entry.size,
        'sha256': await fileSHA256(file),
      });
      progress(++done, selected.length);
    }
    if (done != selected.length) {
      throw const FormatException('ZIP не содержит все выбранные объекты.');
    }
    return out;
  } finally {
    input.closeSync();
  }
}

Future<List<Map<String, dynamic>>> createZip(
  List<Map<String, dynamic>> sources,
  Directory stage,
  String collision,
  void Function(int, int) progress,
) async {
  if (sources.isEmpty || sources.length > archiveEntryLimit) {
    throw const FormatException('Выберите от 1 до 20 000 файлов.');
  }
  final inputs = <String, Map<String, dynamic>>{};
  var total = 0;
  for (final source in sources) {
    var name = safeArchivePath(source['name'] as String);
    if (name.contains('/')) {
      throw const FormatException(
        'Для создания ZIP выбирайте отдельные файлы.',
      );
    }
    final file = File(source['path'] as String);
    if (FileSystemEntity.typeSync(file.path, followLinks: false) !=
        FileSystemEntityType.file) {
      throw FormatException('Файл недоступен: $name');
    }
    if (inputs.containsKey(name.toLowerCase())) {
      if (collision == 'skip') continue;
      if (collision == 'both') {
        final base = name;
        var index = 2;
        while (inputs.containsKey(name.toLowerCase())) {
          name = numberedName(base, index++);
        }
      }
    }
    total -= (inputs[name.toLowerCase()]?['size'] as int?) ?? 0;
    final fileSize = file.lengthSync();
    total += fileSize;
    if (total > archiveByteLimit) {
      throw const FormatException(
        'Общий размер выбранных файлов превышает 2 ГБ.',
      );
    }
    inputs[name.toLowerCase()] = {
      'name': name,
      'path': file.path,
      'size': fileSize,
      'sha256': await fileSHA256(file),
    };
  }
  stage.createSync(recursive: true);
  final zip = File('${stage.path}/archive.zip');
  final encoder = ZipFileEncoder();
  encoder.create(zip.path);
  var done = 0;
  try {
    for (final input in inputs.values) {
      encoder.addFileSync(File(input['path']), input['name']);
      progress(++done, inputs.length * 2);
    }
  } finally {
    encoder.closeSync();
  }
  final check = Directory('${stage.path}/verify')..createSync();
  final verified = await extractZip(
    zip.path,
    check,
    inputs.values.map((e) => e['name'] as String).toSet(),
    (a, b) => progress(inputs.length + a, inputs.length * 2),
  );
  for (final file in verified) {
    if (inputs[(file['name'] as String).toLowerCase()]!['sha256'] !=
        file['sha256']) {
      throw FormatException(
        'Исходный файл изменился при архивировании: ${file['name']}',
      );
    }
  }
  check.deleteSync(recursive: true);
  return [
    {
      'name': 'archive.zip',
      'path': zip.path,
      'size': zip.lengthSync(),
      'sha256': await fileSHA256(zip),
      'included': inputs.length,
      'skipped': sources.length - inputs.length,
    },
  ];
}

String numberedName(String name, int number) {
  final dot = name.lastIndexOf('.');
  return dot <= 0
      ? '$name ($number)'
      : '${name.substring(0, dot)} ($number)${name.substring(dot)}';
}

void archiveWorker(Map<String, dynamic> request) async {
  final port = request['port'] as SendPort;
  try {
    final mode = request['mode'];
    if (mode == 'inspect') {
      Isolate.exit(port, {'result': inspectZip(request['path'])});
    }
    final stage = Directory(request['stage'])..createSync(recursive: true);
    void progress(int done, int total) =>
        port.send({'progress': total == 0 ? 0.0 : done / total});
    final result = mode == 'create'
        ? await createZip(
            (request['sources'] as List).cast<Map<String, dynamic>>(),
            stage,
            request['collision'],
            progress,
          )
        : await extractZip(
            request['path'],
            stage,
            (request['selected'] as List).cast<String>().toSet(),
            progress,
          );
    Isolate.exit(port, {'result': result});
  } catch (e) {
    Isolate.exit(port, {'error': e.toString()});
  }
}
