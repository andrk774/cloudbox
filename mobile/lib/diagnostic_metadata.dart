/// No exception messages, local variables, account names or absolute paths.
Map<String, Object> diagnosticMetadata(Object error, StackTrace stack) {
  final name = error.runtimeType.toString();
  final type = RegExp(r'^[A-Za-z0-9_.$]{1,120}$').hasMatch(name) ? name : 'Error';
  final frame = RegExp(r'package:cloudbox/[A-Za-z0-9_./-]{1,120}\.dart:[0-9]{1,8}:[0-9]{1,8}');
  final frames = frame.allMatches(stack.toString()).take(12).map((m) => m.group(0)!).toList();
  return {'source': 'android', 'event': {'type': type, 'component': 'android', 'frames': frames}};
}
