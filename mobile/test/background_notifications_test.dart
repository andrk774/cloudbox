import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:cloudbox/api.dart';
import 'package:cloudbox/background_notifications.dart';

void main() {
  test('baseline, unread changes, deduplication and empty feeds', () {
    final rows = <Map<String, dynamic>>[
      {'id': 12, 'read_at': '2026-01-01'},
      {'id': 11, 'read_at': null},
      {'id': 8, 'read_at': null},
    ];
    expect(notificationUpdate(rows, null), (newest: 12, alert: false));
    expect(notificationUpdate(rows, 8), (newest: 12, alert: true));
    expect(notificationUpdate(rows, 11), (newest: 12, alert: false));
    expect(notificationUpdate(rows, 12), (newest: 12, alert: false));
    expect(notificationUpdate([], 12), (newest: 12, alert: false));
    expect(notificationUpdate([], null), (newest: 0, alert: false));
  });
  test('authenticated notification endpoint and null items', () async {
    final api = CloudBoxApi(
      'https://cloud.example',
      'test',
      'app-password',
      client: MockClient((request) async {
        expect(request.url.path, '/api/notifications');
        expect(
          request.headers['Authorization'],
          'Basic ${base64Encode(utf8.encode('test:app-password'))}',
        );
        return http.Response('{"items":null,"unread":0}', 200);
      }),
    );
    addTearDown(api.close);
    expect(await api.notifications(), isEmpty);
  });
  test('authentication errors are not interpreted as an empty feed', () async {
    final api = CloudBoxApi(
      'https://cloud.example',
      'test',
      'invalid',
      client: MockClient((_) async => http.Response('{}', 401)),
    );
    addTearDown(api.close);
    await expectLater(api.notifications(), throwsA(isA<ApiException>()));
  });
}
