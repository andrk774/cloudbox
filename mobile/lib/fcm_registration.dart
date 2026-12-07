import 'dart:async';

/// Subscribe before register() because the native callback can arrive before
/// its Future completes. Always cancel on failure/timeout so a late event cannot
/// complete a previous account's registration.
Future<String> waitForFcmRegistration({
  required Stream<String> events,
  required Future<void> Function() register,
  Duration timeout = const Duration(seconds: 12),
}) async {
  final result = Completer<String>();
  final subscription = events.listen(
    (fid) {
      if (!result.isCompleted && fid.isNotEmpty) result.complete(fid);
    },
    onError: (Object error, StackTrace stack) {
      if (!result.isCompleted) result.completeError(error, stack);
    },
  );
  try {
    final values = await Future.wait<Object?>([
      result.future,
      Future<void>.sync(register),
    ], eagerError: true).timeout(timeout);
    return values.first! as String;
  } finally {
    await subscription.cancel();
  }
}
