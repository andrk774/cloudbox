import 'dart:convert';
import 'package:flutter_test/flutter_test.dart';
import 'package:cloudbox/diagnostic_metadata.dart';

void main() {
  test('only app code locations survive; messages and paths are excluded', () {
    final stack = StackTrace.fromString('#0 fn (package:cloudbox/screens/files.dart:12:3)\n'
      '#1 fn (file:///private/account/document.dart:5:6)\n'
      '#2 fn (https://example.test/file?token=private:1:2)');
    final event = diagnosticMetadata(StateError('secret contents and password'), stack);
    final raw = jsonEncode(event);
    expect(event['source'], 'android');
    expect((event['event'] as Map)['frames'], ['package:cloudbox/screens/files.dart:12:3']);
    expect(raw, isNot(contains('secret')));
    expect(raw, isNot(contains('private')));
    expect(raw, isNot(contains('password')));
  });
  test('stack is bounded to twelve frames', () {
    final stack = StackTrace.fromString(List.generate(30, (i) => '#$i fn (package:cloudbox/main.dart:$i:1)').join('\n'));
    final event = diagnosticMetadata(Exception('message'), stack);
    expect(((event['event'] as Map)['frames'] as List).length, 12);
  });
}
