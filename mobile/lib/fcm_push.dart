import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:crypto/crypto.dart';
import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'api.dart';
import 'storage.dart';
import 'fcm_registration.dart';

@pragma('vm:entry-point')
Future<void> cloudBoxFcmBackground(RemoteMessage message) async {
  try {
    await Firebase.initializeApp();
    await FcmPush.receive(message);
  } catch (_) {
    /* Polling remains available. */
  }
}

class FcmPush {
  static final _prefs = SharedPreferencesAsync();
  static bool _listeners = false;
  static Future<void>? _registration;
  static Future<bool> enabled() async =>
      Platform.isAndroid && (await _prefs.getBool('fcm_enabled') ?? false);
  static String accountKey(Account a) => sha256
      .convert(utf8.encode('${a.server}\n${a.user}\n${a.password}'))
      .toString();
  static Future<String> status() async =>
      await _prefs.getString('fcm_status') ?? 'FCM выключен';
  static Future<void> _init() async {
    if (!Platform.isAndroid) {
      throw StateError('FCM пока доступен только на Android');
    }
    await Firebase.initializeApp();
    FirebaseMessaging.onBackgroundMessage(cloudBoxFcmBackground);
    if (!_listeners) {
      _listeners = true;
      FirebaseMessaging.onMessage.listen((m) => receive(m).catchError((_) {}));
      FirebaseMessaging.instance.onRegistered.listen((fid) {
        // Explicit registration already awaits this event. Do not call register()
        // from the callback: register() emits onRegistered even for the same FID.
        if (_registration == null) {
          unawaited(_syncRegistered(fid).catchError((_) {}));
        }
      });
    }
  }

  static Future<void> resume() async {
    if (!await enabled()) return;
    final a = await Storage.load();
    if (a == null || await _prefs.getString('fcm_account') != accountKey(a)) {
      return;
    }
    try {
      await _init();
      await _register(a);
    } catch (_) {
      await _prefs.setString(
        'fcm_status',
        'FCM недоступен. Можно включить фоновую проверку без Google.',
      );
    }
  }

  static Future<bool> setEnabled(bool value) async {
    if (!value) {
      await disable();
      return false;
    }
    final a = await Storage.load();
    if (a == null) throw StateError('Сначала войдите в CloudBox');
    if (CloudBoxApi.normalizeServer(a.server).scheme != 'https') {
      throw StateError('Для FCM нужен HTTPS');
    }
    try {
      await _init();
      final permission = await FirebaseMessaging.instance.requestPermission();
      if (permission.authorizationStatus == AuthorizationStatus.denied) {
        throw StateError('Разрешите уведомления в Android');
      }
      final binding = List.generate(
        32,
        (_) => Random.secure().nextInt(256).toRadixString(16).padLeft(2, '0'),
      ).join();
      await _prefs.setString('fcm_binding', binding);
      await _prefs.setString('fcm_account', accountKey(a));
      await _prefs.setBool('fcm_enabled', true);
      await FirebaseMessaging.instance.setAutoInitEnabled(true);
      await _register(a);
      return true;
    } catch (_) {
      await _prefs.setBool('fcm_enabled', false);
      await _prefs.setString(
        'fcm_status',
        'FCM не включён. Проверьте разрешение уведомлений, настройки Firebase и Google Play Services.',
      );
      try {
        await FirebaseMessaging.instance.setAutoInitEnabled(false);
      } catch (_) {}
      rethrow;
    }
  }

  static Future<void> _register(Account a) async {
    final pending = _registration ??= _requestRegistration(a);
    try {
      await pending;
    } finally {
      if (identical(_registration, pending)) _registration = null;
    }
  }

  static Future<void> _requestRegistration(Account a) async {
    final binding = await _prefs.getString('fcm_binding');
    if (binding == null) return;
    final messaging = FirebaseMessaging.instance;
    final fid = await waitForFcmRegistration(
      events: messaging.onRegistered,
      register: () => messaging.register(),
    );
    await _saveRegistration(a, binding, fid);
  }

  static Future<void> _syncRegistered(String fid) async {
    final a = await Storage.load();
    final binding = await _prefs.getString('fcm_binding');
    if (a == null || binding == null) return;
    await _saveRegistration(a, binding, fid);
  }

  static Future<void> _saveRegistration(
    Account a,
    String binding,
    String token,
  ) async {
    if (!await enabled() ||
        await _prefs.getString('fcm_account') != accountKey(a) ||
        await _prefs.getString('fcm_binding') != binding) {
      return;
    }
    // The server's existing token field accepts FIDs during the FCM transition.
    // Keep the old binding until registration succeeds, then remove its legacy token.
    final api = CloudBoxApi(a.server, a.user, a.password);
    try {
      final configured = await api.registerFcm(token, binding);
      final current = await Storage.load();
      if (!await enabled() ||
          binding != await _prefs.getString('fcm_binding') ||
          current == null ||
          accountKey(current) != accountKey(a)) {
        await api.unregisterFcm(token, binding);
        return;
      }
      final old = await _prefs.getString('fcm_token');
      await _prefs.setString('fcm_token', token);
      if (old != null && old != token) {
        try {
          await api.unregisterFcm(old, binding);
        } catch (_) {}
      }
      await _prefs.setString(
        'fcm_status',
        configured ? 'Устройство зарегистрировано. Отправьте тестовый push.' : 'Устройство зарегистрировано, но серверный ключ Firebase не подключён.',
      );
    } finally {
      api.close();
    }
  }

  static Future<void> disable({CloudBoxApi? accountApi}) async {
    final a = await Storage.load(),
        token = await _prefs.getString('fcm_token'),
        binding = await _prefs.getString('fcm_binding');
    await _prefs.setBool('fcm_enabled', false);
    await _prefs.remove('fcm_binding');
    await _prefs.remove('fcm_account');
    await _prefs.remove('fcm_token');
    await _prefs.setString('fcm_status', 'FCM выключен');
    if ((a != null || accountApi != null) && token != null && binding != null) {
      final api = accountApi ?? CloudBoxApi(a!.server, a.user, a.password);
      try {
        await api
            .unregisterFcm(token, binding)
            .timeout(const Duration(seconds: 5));
      } catch (_) {
      } finally {
        if (accountApi == null) api.close();
      }
    }
    try {
      await FirebaseMessaging.instance.setAutoInitEnabled(false);
      await FirebaseMessaging.instance.unregister();
    } catch (_) {}
  }

  static Future<void> test() async {
    final a = await Storage.load(),
        token = await _prefs.getString('fcm_token'),
        binding = await _prefs.getString('fcm_binding');
    if (!await enabled() || a == null || token == null || binding == null) {
      throw StateError('Сначала включите FCM');
    }
    final api = CloudBoxApi(a.server, a.user, a.password);
    try {
      await api.testFcm(token, binding);
    } finally {
      api.close();
    }
  }

  static Future<void> receive(RemoteMessage message) async {
    if (!await enabled() ||
        message.data['binding'] != await _prefs.getString('fcm_binding')) {
      return;
    }
    final a = await Storage.load();
    if (a == null || await _prefs.getString('fcm_account') != accountKey(a)) {
      return;
    }
    final api = CloudBoxApi(a.server, a.user, a.password);
    try {
      // Recheck account credentials for every incoming push; revoked passwords
      // cannot display private content or stale notifications.
      await api.me();
      final test = message.data['kind'] == 'test';
      if (!test) {
        final id = int.tryParse(message.data['notification_id'] ?? '');
        final key =
            'notifications_last_${sha256.convert(utf8.encode('${a.server}\n${a.user}'))}';
        if (id == null || id <= (await _prefs.getInt(key) ?? 0)) return;
        final rows = await api.notifications();
        if (!rows.any((r) => r['id'] == id && r['read_at'] == null)) {
          return;
        }
      }
      final current = await Storage.load();
      if (!await enabled() ||
          current == null ||
          accountKey(current) != accountKey(a) ||
          message.data['binding'] != await _prefs.getString('fcm_binding')) {
        return;
      }
      final plugin = FlutterLocalNotificationsPlugin();
      await plugin.initialize(
        settings: const InitializationSettings(
          android: AndroidInitializationSettings('ic_notification'),
        ),
      );
      final android = plugin
          .resolvePlatformSpecificImplementation<
            AndroidFlutterLocalNotificationsPlugin
          >();
      if (await android?.areNotificationsEnabled() != true) {
        await _prefs.setString(
          'fcm_status',
          'Push получен, но уведомления запрещены в Android',
        );
        return;
      }
      await plugin.show(
        id: 7101,
        title: 'CloudBox',
        body: test
            ? 'Тестовый push получен телефоном.'
            : 'Есть новые уведомления. Откройте CloudBox.',
        notificationDetails: const NotificationDetails(
          android: AndroidNotificationDetails(
            'cloudbox_fcm',
            'Push CloudBox',
            importance: Importance.high,
            priority: Priority.high,
            visibility: NotificationVisibility.private,
          ),
        ),
      );
      if (!test) {
        final key =
            'notifications_last_${sha256.convert(utf8.encode('${a.server}\n${a.user}'))}';
        final id = int.tryParse(message.data['notification_id'] ?? '') ?? 0;
        if (id > (await _prefs.getInt(key) ?? 0)) await _prefs.setInt(key, id);
      }
      await _prefs.setString(
        'fcm_status',
        'Push получен телефоном: ${DateTime.now().toLocal()}',
      );
      final token = await _prefs.getString('fcm_token');
      if (token != null) await api.receiptFcm(token, message.data['binding']!);
    } finally {
      api.close();
    }
  }
}
