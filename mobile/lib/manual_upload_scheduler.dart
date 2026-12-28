import 'dart:io';

import 'package:workmanager/workmanager.dart';

import 'api.dart';
import 'offline.dart';

class ManualUploadScheduler {
  static const task = 'ru.mangoecosystem.cloudbox.manual';
  static final _legacyCleaned = <String>{};
  static String key(CloudBoxApi api) =>
      OfflineStore.accountKey(api.base.toString(), api.user);
  static String name(String account) => '$task.$account';
  static Future<void> cleanupLegacy(CloudBoxApi api) async {
    if (!Platform.isAndroid) return;
    final account = key(api);
    if (!_legacyCleaned.contains(account)) {
      await Workmanager().cancelByUniqueName('${name(account)}.recovery');
      _legacyCleaned.add(account);
    }
  }

  static Future<void> schedule(CloudBoxApi api) async {
    if (!Platform.isAndroid) return;
    await cleanupLegacy(api);
    final account = key(api);
    // Policy is checked again by the worker before each chunk. Connected lets
    // an explicitly approved one-job mobile override run even with Wi-Fi default.
    final constraints = Constraints(
      networkType: NetworkType.connected,
      requiresBatteryNotLow: true,
      requiresStorageNotLow: true,
    );
    await Workmanager().registerOneOffTask(
      name(account),
      task,
      // This plugin maps update to Android APPEND_OR_REPLACE. Unlike KEEP,
      // it cannot lose a newly enqueued job racing the current worker's exit.
      // Unlike periodic work, a completed/paused-only queue stops waking the app.
      existingWorkPolicy: ExistingWorkPolicy.update,
      inputData: {'account': account},
      constraints: constraints,
      backoffPolicy: BackoffPolicy.exponential,
      backoffPolicyDelay: const Duration(minutes: 1),
    );
  }

  static Future<void> cancel(CloudBoxApi api) async {
    if (!Platform.isAndroid) return;
    final account = key(api);
    await Workmanager().cancelByUniqueName(name(account));
    await Workmanager().cancelByUniqueName('${name(account)}.recovery');
  }
}
