import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';

import 'api.dart';

/// Only complete downloads from the still-active account may reach an external
/// viewer. Server-controlled names are display text, never filesystem paths.
Future<void> openDownloadedPreview({
  required Node node,
  required Stream<List<int>> bytes,
  required Directory directory,
  required Future<bool> Function() accountIsCurrent,
  required Future<void> Function(String path) open,
  void Function(double)? onProgress,
}) async {
  final key = sha256.convert(utf8.encode(node.id)).toString();
  final ext =
      RegExp(r'\.[a-zA-Z0-9]{1,16}$').firstMatch(node.name)?.group(0) ?? '';
  final file = File(
    '${directory.path}/$key-${DateTime.now().microsecondsSinceEpoch}$ext',
  );
  final partial = File('${file.path}.part');
  bool opened = false;
  try {
    if (!await accountIsCurrent()) {
      await bytes.listen((_) {}).cancel();
      return;
    }
    await directory.create(recursive: true);
    final sink = await partial.open(mode: FileMode.write);
    var size = 0;
    try {
      await for (final chunk in bytes.timeout(const Duration(seconds: 60))) {
        if (!await accountIsCurrent()) throw const PreviewCancelled();
        size += chunk.length;
        if (size > node.size) {
          throw const FileSystemException(
            'Размер файла изменился. Обновите список и повторите.',
          );
        }
        await sink.writeFrom(chunk);
        onProgress?.call(node.size == 0 ? 1 : size / node.size);
      }
    } finally {
      await sink.close();
    }
    if (size != node.size) {
      throw const FileSystemException(
        'Файл загрузился не полностью. Повторите скачивание.',
      );
    }
    if (!await accountIsCurrent()) return;
    await partial.rename(file.path);
    if (!await accountIsCurrent()) return;
    await open(file.path);
    opened = true;
  } finally {
    if (await partial.exists()) await partial.delete();
    if (!opened && await file.exists()) await file.delete();
  }
}

class PreviewCancelled implements Exception {
  const PreviewCancelled();
  @override
  String toString() =>
      'Скачивание отменено: аккаунт изменился или экран закрыт.';
}
