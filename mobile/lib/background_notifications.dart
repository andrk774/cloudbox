import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:workmanager/workmanager.dart';

import 'api.dart';
import 'storage.dart';

/// Periodic polling, independent of Firebase and Google Play Services.
class BackgroundNotifications {
  static const task = 'ru.mangoecosystem.cloudbox.notifications';
  static const _enabled = 'notifications_enabled';
  static const _generation = 'notifications_generation';
  static final _prefs = SharedPreferencesAsync();
  static bool get supported => Platform.isAndroid;
  static Future<bool> enabled() async =>
      supported && (await _prefs.getBool(_enabled) ?? false);
  static Future<FlutterLocalNotificationsPlugin> _plugin() async {
    final plugin = FlutterLocalNotificationsPlugin();
    await plugin.initialize(
      settings: const InitializationSettings(
        android: AndroidInitializationSettings('ic_notification'),
      ),
    );
    return plugin;
  }

  static Future<bool> setEnabled(bool value) async {
    if (!supported) return false;
    if (value) {
      final plugin = await _plugin();
      final android = plugin
          .resolvePlatformSpecificImplementation<
            AndroidFlutterLocalNotificationsPlugin
          >();
      if (await android?.requestNotificationsPermission() != true) return false;
    }
    await _prefs.setString(
      _generation,
      DateTime.now().microsecondsSinceEpoch.toString(),
    );
    await _prefs.setBool(_enabled, value);
    if (value) {
      try {
        await schedule();
      } catch (_) {
        await _prefs.setBool(_enabled, false);
        rethrow;
      }
    } else {
      await Workmanager().cancelByUniqueName(task);
      await (await _plugin()).cancel(id: 7101);
    }
    return value;
  }

  static Future<void> schedule() async {
    if (!supported) return;
    await Workmanager().registerPeriodicTask(
      task,
      task,
      frequency: const Duration(minutes: 15),
      existingWorkPolicy: ExistingPeriodicWorkPolicy.keep,
      constraints: Constraints(networkType: NetworkType.connected),
    );
  }

  static String _accountKey(Account a) =>
      sha256.convert(utf8.encode('${a.server}\n${a.user}')).toString();
  static Future<bool> poll() async {
    if (!await enabled()) return true;
    final generation = await _prefs.getString(_generation);
    final account = await Storage.load();
    if (account == null) return true;
    final key = 'notifications_last_${_accountKey(account)}';
    final api = CloudBoxApi(account.server, account.user, account.password);
    try {
      final plugin = await _plugin();
      final android = plugin
          .resolvePlatformSpecificImplementation<
            AndroidFlutterLocalNotificationsPlugin
          >();
      if (await android?.areNotificationsEnabled() != true) return true;
      final rows = await api.notifications();
      final last = await _prefs.getInt(key);
      final update = notificationUpdate(rows, last);
      final current = await Storage.load();
      if (!await enabled() ||
          generation != await _prefs.getString(_generation) ||
          current == null ||
          _accountKey(current) != _accountKey(account) ||
          current.password != account.password) {
        return true;
      }
      if (update.alert) {
        await plugin.show(
          id: 7101,
          title: 'CloudBox',
          body: 'Есть новые уведомления. Откройте приложение.',
          notificationDetails: const NotificationDetails(
            android: AndroidNotificationDetails(
              'cloudbox_background',
              'Обновления CloudBox',
              channelDescription: 'Периодическая проверка без Google-сервисов',
              visibility: NotificationVisibility.private,
              onlyAlertOnce: true,
            ),
          ),
        );
      }
      await _prefs.setInt(key, update.newest);
      return true;
    } on ApiException catch (e) {
      return e.status == 401 || e.status == 403;
    } catch (_) {
      return false;
    } finally {
      api.close();
    }
  }
}

/// First poll establishes a baseline; old/read items do not alert.
({int newest, bool alert}) notificationUpdate(
  List<Map<String, dynamic>> rows,
  int? last,
) {
  var newest = last ?? 0;
  var alert = false;
  for (final row in rows) {
    final id = (row['id'] as num).toInt();
    if (id > newest) newest = id;
    if (last != null && id > last && row['read_at'] == null) alert = true;
  }
  return (newest: newest, alert: alert);
}
