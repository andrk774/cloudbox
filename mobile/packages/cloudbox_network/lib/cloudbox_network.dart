import 'package:flutter/services.dart';

/// Registered by Flutter in both the activity and Workmanager's headless engine.
class CloudBoxNetwork {
  static const channel = MethodChannel('cloudbox/network-policy');
  static Future<Map<String, Object?>> snapshot() async =>
      Map<String, Object?>.from(
        await channel.invokeMethod<Map>('snapshot') ?? const {},
      );
}
