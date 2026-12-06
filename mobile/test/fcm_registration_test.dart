import 'dart:async';

import 'package:flutter_test/flutter_test.dart';

import 'package:cloudbox/fcm_registration.dart';

void main() {
  test(
    'registration captures synchronous callback and removes listener',
    () async {
      final events = StreamController<String>.broadcast(sync: true);
      var calls = 0;
      final fid = await waitForFcmRegistration(
        events: events.stream,
        register: () async {
          calls++;
          events.add('installation-id');
          events.add('duplicate');
        },
      );
      expect(fid, 'installation-id');
      expect(calls, 1);
      expect(events.hasListener, isFalse);
      await events.close();
    },
  );

  test(
    'missing callback times out and a late event cannot satisfy a retry',
    () async {
      final events = StreamController<String>.broadcast(sync: true);
      await expectLater(
        waitForFcmRegistration(
          events: events.stream,
          register: () async {},
          timeout: const Duration(milliseconds: 10),
        ),
        throwsA(isA<TimeoutException>()),
      );
      expect(events.hasListener, isFalse);
      events.add('stale');
      expect(
        await waitForFcmRegistration(
          events: events.stream,
          register: () async {
            events.add('current');
          },
        ),
        'current',
      );
      await events.close();
    },
  );

  test('native registration failure propagates and cancels listener', () async {
    final events = StreamController<String>.broadcast(sync: true);
    await expectLater(
      waitForFcmRegistration(
        events: events.stream,
        register: () async {
          throw StateError('unavailable');
        },
      ),
      throwsStateError,
    );
    expect(events.hasListener, isFalse);
    await events.close();
  });
}
