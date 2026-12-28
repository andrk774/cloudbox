import 'dart:io';

import 'package:battery_plus/battery_plus.dart';
import 'package:cloudbox_network/cloudbox_network.dart';
import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:shared_preferences/shared_preferences.dart';

class TransferPolicy {
  final bool mobile;
  final bool roaming;
  final int mobileVideoLimitMb;
  const TransferPolicy({
    this.mobile = false,
    this.roaming = false,
    this.mobileVideoLimitMb = 20,
  });
  static Future<TransferPolicy> load() async {
    final p = await SharedPreferences.getInstance();
    await p.reload();
    return TransferPolicy(
      mobile: p.getBool('transfer_mobile') ?? false,
      roaming: p.getBool('transfer_roaming') ?? false,
      mobileVideoLimitMb: p.getInt('transfer_video_mb') ?? 20,
    );
  }

  Future<void> save() async {
    final p = await SharedPreferences.getInstance();
    await p.setBool('transfer_mobile', mobile);
    await p.setBool('transfer_roaming', roaming);
    await p.setInt('transfer_video_mb', mobileVideoLimitMb);
  }

  String? reason({
    required bool connected,
    required bool wifi,
    bool? isRoaming = false,
    required int battery,
    required bool charging,
    required int size,
    required bool video,
    bool overrideNetwork = false,
  }) {
    if (!connected) return 'Нет сети';
    if (!charging && battery < 15) return 'Ожидание заряда: меньше 15%';
    if (!wifi && !overrideNetwork && !mobile) return 'Ожидание Wi-Fi';
    if (!wifi && !overrideNetwork && !roaming && isRoaming != false) {
      return isRoaming == true
          ? 'Передачи в роуминге запрещены'
          : 'Не удалось определить роуминг. Ожидание Wi-Fi';
    }
    if (!wifi &&
        !overrideNetwork &&
        video &&
        size > mobileVideoLimitMb * 1024 * 1024) {
      return 'Видео превышает лимит мобильной сети';
    }
    return null;
  }

  Future<String?> currentReason({
    required int size,
    required bool video,
    bool overrideNetwork = false,
  }) async {
    final network = await Connectivity().checkConnectivity();
    bool connected = !network.contains(ConnectivityResult.none);
    bool wifi =
        network.contains(ConnectivityResult.wifi) ||
        network.contains(ConnectivityResult.ethernet);
    bool? isRoaming = wifi ? false : null;
    if (Platform.isAndroid) {
      try {
        final native = await CloudBoxNetwork.snapshot();
        connected = native['connected'] == true;
        wifi = native['wifi'] == true;
        isRoaming = native['roaming'] as bool?;
      } catch (_) {
        // A missing/failed detector must not silently grant roaming traffic.
        isRoaming = wifi ? false : null;
      }
    }
    final battery = Battery();
    return reason(
      connected: connected,
      wifi: wifi,
      isRoaming: isRoaming,
      battery: await battery.batteryLevel,
      charging:
          await battery.batteryState == BatteryState.charging ||
          await battery.batteryState == BatteryState.full,
      size: size,
      video: video,
      overrideNetwork: overrideNetwork,
    );
  }
}
