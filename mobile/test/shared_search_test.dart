import 'dart:convert';

import 'package:cloudbox/api.dart';
import 'package:cloudbox/screens/files.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  testWidgets(
    'shared results show owner, respect read-only and refresh on resume',
    (tester) async {
      var visible = true;
      var queries = 0;
      final api = CloudBoxApi(
        'https://cloudbox.test',
        'tester',
        'fake',
        client: MockClient((req) async {
          Object result;
          switch (req.url.path) {
            case '/api/files':
              result = {'items': [], 'can_write': true};
            case '/api/ai/status':
              result = {'text': false};
            case '/api/search':
              queries++;
              expectSync(req.url.queryParameters, {
                'q': 'смета',
                'scope': 'shared',
              });
              result = [
                {'id': '123', 'name': 'Личное'},
                if (visible)
                  {
                    'id': '456',
                    'name': 'Смета.txt',
                    'owner': 'Алиса',
                    'can_write': false,
                    'snippet': 'фрагмент',
                  },
              ];
            default:
              throw StateError(req.url.path);
          }
          return http.Response.bytes(
            utf8.encode(jsonEncode(result)),
            200,
            headers: {'content-type': 'application/json'},
          );
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: FilesScreen(api: api, parent: 'root-test'),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Поиск'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextFormField), 'смета');
      await tester.tap(find.byType(Switch));
      await tester.tap(find.text('Найти'));
      await tester.pumpAndSettle();
      expect(find.text('Личное'), findsNothing);
      expect(find.textContaining('Алиса'), findsOneWidget);
      expect(find.textContaining('фрагмент'), findsOneWidget);
      await tester.tap(find.byTooltip('Действия с файлом'));
      await tester.pumpAndSettle();
      expect(find.text('Переименовать'), findsNothing);
      expect(find.text('Удалить'), findsNothing);
      await tester.tapAt(const Offset(4, 4));
      await tester.pumpAndSettle();
      visible = false;
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
      await tester.pumpAndSettle();
      expect(queries, 2);
      expect(find.textContaining('Алиса'), findsNothing);
      expect(find.text('Ничего не найдено'), findsOneWidget);
      visible = true;
      await tester.pump(const Duration(seconds: 16));
      await tester.pumpAndSettle();
      expect(queries, 3);
      expect(find.textContaining('фрагмент'), findsOneWidget);
      visible = false;
      await tester.pump(const Duration(seconds: 16));
      await tester.pumpAndSettle();
      expect(find.textContaining('фрагмент'), findsNothing);
      expect(queries, 4);
      await tester.pumpWidget(const SizedBox.shrink());
    },
  );
}
