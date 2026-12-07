import 'dart:async';

import 'package:crypto/crypto.dart';

class IntegrityException implements Exception {
  final String message;
  const IntegrityException(this.message);
  @override
  String toString() => message;
}

class _DigestSink implements Sink<Digest> {
  Digest? result;
  @override
  void add(Digest data) {
    result = data;
  }

  @override
  void close() {}
}

/// Errors are emitted before the stream completes, so consumers can atomically
/// promote a .part file only after BOTH the size and SHA-256 have been checked.
Stream<List<int>> verifiedBytes(
  Stream<List<int>> source, {
  required int size,
  required String sha256Hex,
  void Function(int, int)? onProgress,
}) async* {
  final digest = _DigestSink();
  final hash = sha256.startChunkedConversion(digest);
  var received = 0;
  try {
    await for (final bytes in source.timeout(const Duration(seconds: 60))) {
      received += bytes.length;
      if (received > size) {
        throw const IntegrityException(
          'Получено больше данных, чем указано сервером.',
        );
      }
      hash.add(bytes);
      onProgress?.call(received, size);
      yield bytes;
    }
  } finally {
    hash.close();
  }
  if (received != size) {
    throw const IntegrityException(
      'Файл скачан не полностью. Повторите скачивание.',
    );
  }
  if (digest.result.toString() != sha256Hex.toLowerCase()) {
    throw const IntegrityException(
      'Контрольная сумма SHA-256 не совпала. Повреждённый файл не сохранён.',
    );
  }
}

class VerifiedDownload {
  final Stream<List<int>> bytes;
  final int size;
  VerifiedDownload(this.bytes, this.size);
}
