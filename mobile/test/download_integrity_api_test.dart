import 'dart:convert';

import 'package:cloudbox/api.dart';
import 'package:cloudbox/verified_download.dart';
import 'package:crypto/crypto.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  final bytes = utf8.encode('verified file');
  final headers = {
    'x-checksum-sha256': sha256.convert(bytes).toString(),
    'content-length': '${bytes.length}',
  };
  CloudBoxApi api(http.Response response) => CloudBoxApi(
    'https://example.test',
    'alice',
    'app-password',
    client: MockClient((request) async {
      expect(request.followRedirects, false);
      expect(request.headers['authorization'], startsWith('Basic '));
      return response;
    }),
  );
  test('file download accepts only a complete matching hash', () async {
    final stream = await api(http.Response.bytes(bytes, 200, headers: headers))
        .download('file');
    expect(await stream.expand((v) => v).toList(), bytes);
    final bad = await api(
      http.Response.bytes(List.filled(bytes.length, 0), 200, headers: headers),
    ).download('file');
    await expectLater(bad.drain<void>(), throwsA(isA<IntegrityException>()));
  });
  test(
    'missing checksum and redirects do not expose an unverified download',
    () async {
      await expectLater(
        api(http.Response.bytes(bytes, 200)).download('file'),
        throwsA(isA<IntegrityException>()),
      );
      await expectLater(
        api(http.Response('', 302, headers: {'location': 'https://other.test'}))
            .download('file'),
        throwsA(isA<IntegrityException>()),
      );
    },
  );
  test(
    'archive requires completeness flag and exposes structured omissions',
    () async {
      await expectLater(
        api(http.Response.bytes(bytes, 200, headers: headers))
            .downloadZip('folder'),
        throwsA(isA<IntegrityException>()),
      );
      final result = await api(
        http.Response.bytes(
          bytes,
          200,
          headers: {...headers, 'x-cloudbox-archive-complete': 'true'},
        ),
      ).downloadZip('folder');
      expect(await result.bytes.expand((v) => v).toList(), bytes);
      final incomplete = api(
        http.Response(
          jsonEncode({
            'error': 'Incomplete ZIP',
            'report': {
              'errors': [
                {'path': 'missing.txt', 'reason': 'not found'},
              ],
            },
          }),
          409,
        ),
      );
      await expectLater(
        incomplete.downloadZip('folder'),
        throwsA(
          isA<ApiException>().having(
            (e) => e.message,
            'omitted file',
            contains('missing.txt'),
          ),
        ),
      );
    },
  );
}
