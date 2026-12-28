import 'package:cloudbox/transfer_policy.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

void main() {
  String? reason(
    TransferPolicy policy, {
    bool connected = true,
    bool wifi = false,
    bool? isRoaming = false,
    int battery = 60,
    bool charging = false,
    int size = 0,
    bool video = false,
    bool override = false,
  }) => policy.reason(
    connected: connected,
    wifi: wifi,
    isRoaming: isRoaming,
    battery: battery,
    charging: charging,
    size: size,
    video: video,
    overrideNetwork: override,
  );

  test('default policy retains Wi-Fi and low battery restrictions', () {
    const policy = TransferPolicy();
    expect(reason(policy), 'Ожидание Wi-Fi');
    expect(reason(policy, wifi: true), isNull);
    expect(reason(policy, wifi: true, battery: 14), contains('15%'));
    expect(reason(policy, wifi: true, battery: 4, charging: true), isNull);
    expect(reason(policy, connected: false, override: true), 'Нет сети');
  });
  test(
    'explicit override bypasses mobile video size but never offline or battery',
    () {
      const policy = TransferPolicy(mobile: true, mobileVideoLimitMb: 20);
      expect(
        reason(policy, size: 21 * 1024 * 1024, video: true),
        contains('лимит'),
      );
      expect(
        reason(policy, size: 21 * 1024 * 1024, video: true, override: true),
        isNull,
      );
      expect(reason(policy, size: 21 * 1024 * 1024, video: false), isNull);
      expect(reason(policy, battery: 1, override: true), contains('15%'));
    },
  );
  test('roaming and unknown transports require separate consent; Wi-Fi remains allowed', () {
    const homeOnly = TransferPolicy(mobile: true);
    expect(reason(homeOnly, isRoaming: false), isNull);
    expect(reason(homeOnly, isRoaming: true), contains('роуминге'));
    expect(reason(homeOnly, isRoaming: null), contains('определить'));
    expect(reason(homeOnly, wifi: true, isRoaming: null), isNull);
    expect(reason(homeOnly, isRoaming: true, override: true), isNull);
    const roaming = TransferPolicy(mobile: true, roaming: true);
    expect(reason(roaming, isRoaming: true), isNull);
    expect(reason(roaming, isRoaming: null), isNull);
    expect(reason(roaming, isRoaming: true, battery: 1), contains('15%'));
    expect(
      reason(roaming, isRoaming: true, size: 21 * 1024 * 1024, video: true),
      contains('лимит'),
    );
  });
  test(
    'mobile and roaming preferences persist independently with safe default',
    () async {
      SharedPreferences.setMockInitialValues({'transfer_mobile': true});
      expect((await TransferPolicy.load()).roaming, isFalse);
      await const TransferPolicy(
        mobile: true,
        roaming: true,
        mobileVideoLimitMb: 50,
      ).save();
      final loaded = await TransferPolicy.load();
      expect(loaded.mobile, isTrue);
      expect(loaded.roaming, isTrue);
      expect(loaded.mobileVideoLimitMb, 50);
    },
  );
}
