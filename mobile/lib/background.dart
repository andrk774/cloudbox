import 'dart:io';

import 'package:flutter/widgets.dart';
import 'package:workmanager/workmanager.dart';

import 'api.dart';
import 'autoupload.dart';
import 'storage.dart';
import 'background_notifications.dart';
import 'diagnostics.dart';
import 'transfer_policy.dart';

@pragma('vm:entry-point')
void uploadDispatcher() {
  Workmanager().executeTask((task, data) async {
    WidgetsFlutterBinding.ensureInitialized();
    if (task == BackgroundNotifications.task) {
      try {
        return await BackgroundNotifications.poll();
      } catch (error, stack) {
        await Diagnostics.capture(error, stack);
        return false;
      }
    }
    final account = await Storage.load();
    if (account == null || !await AutoUpload.enabled()) return true;
    final api = CloudBoxApi(account.server, account.user, account.password);
    try {
      final result = await AutoUpload.run(api, background: true);
      return result.failed == 0;
    } catch (error, stack) {
      await Diagnostics.capture(error, stack);
      return false;
    } finally {
      api.close();
    }
  });
}

class BackgroundUpload {
  static const task = 'ru.mangoecosystem.cloudbox.photos';
  static bool get supported => Platform.isAndroid || Platform.isIOS;
  static Future<void> initialize() async {
    if (!supported) return;
    await Workmanager().initialize(uploadDispatcher);
    if (await BackgroundNotifications.enabled()) {
      await BackgroundNotifications.schedule();
    }
    if (await AutoUpload.enabled()) await schedule();
  }

  static Future<void> schedule() async {
    if (!supported) return;
    final policy = await TransferPolicy.load();
    await Workmanager().registerPeriodicTask(
      task,
      task,
      frequency: const Duration(minutes: 15),
      existingWorkPolicy: ExistingPeriodicWorkPolicy.keep,
      constraints: Constraints(
        networkType: policy.mobile
            ? NetworkType.connected
            : NetworkType.unmetered,
        requiresBatteryNotLow: true,
      ),
    );
  }

  static Future<void> cancel() async {
    if (supported) await Workmanager().cancelByUniqueName(task);
  }
}
