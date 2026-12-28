import 'package:cloudbox/transfer_policy.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  String? reason(
    TransferPolicy policy, {
    bool connected = true,
    bool wifi = false,
    int battery = 60,
    bool charging = false,
    int size = 0,
    bool video = false,
    bool override = false,
  }) => policy.reason(
    connected: connected,
    wifi: wifi,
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
}
