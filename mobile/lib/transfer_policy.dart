import 'package:battery_plus/battery_plus.dart';
import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:shared_preferences/shared_preferences.dart';

class TransferPolicy {
  final bool mobile;
  final int mobileVideoLimitMb;
  const TransferPolicy({this.mobile = false, this.mobileVideoLimitMb = 20});
  static Future<TransferPolicy> load() async {
    final p = await SharedPreferences.getInstance();
    await p.reload();
    return TransferPolicy(
      mobile: p.getBool('transfer_mobile') ?? false,
      mobileVideoLimitMb: p.getInt('transfer_video_mb') ?? 20,
    );
  }

  Future<void> save() async {
    final p = await SharedPreferences.getInstance();
    await p.setBool('transfer_mobile', mobile);
    await p.setInt('transfer_video_mb', mobileVideoLimitMb);
  }

  String? reason({
    required bool connected,
    required bool wifi,
    required int battery,
    required bool charging,
    required int size,
    required bool video,
    bool overrideNetwork = false,
  }) {
    if (!connected) return 'Нет сети';
    if (!charging && battery < 15) return 'Ожидание заряда: меньше 15%';
    if (!wifi && !overrideNetwork && !mobile) return 'Ожидание Wi-Fi';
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
    final battery = Battery();
    return reason(
      connected: !network.contains(ConnectivityResult.none),
      wifi:
          network.contains(ConnectivityResult.wifi) ||
          network.contains(ConnectivityResult.ethernet),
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
