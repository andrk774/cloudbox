import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'api.dart';
import 'diagnostic_metadata.dart';
import 'storage.dart';

/// Best-effort, opt-in reports for the active Android account only.
class Diagnostics {
  static final _prefs = SharedPreferencesAsync();
  static bool _busy = false;
  static bool _installed = false;
  static String _key(Account a) => sha256.convert(utf8.encode('${a.server}\n${a.user}')).toString();
  static Future<bool> enabled() async {
    final account = await Storage.load();
    return Platform.isAndroid && account != null && (await _prefs.getBool('diagnostics_${_key(account)}') ?? false);
  }
  static Future<void> setEnabled(bool value) async {
    final account = await Storage.load();
    if (account != null) await _prefs.setBool('diagnostics_${_key(account)}', value);
  }
  static void install() {
    if (_installed || !Platform.isAndroid) return;
    _installed = true;
    final previousFlutter = FlutterError.onError;
    FlutterError.onError = (details) {
      unawaited(capture(details.exception, details.stack ?? StackTrace.current));
      previousFlutter?.call(details);
    };
    final previousPlatform = PlatformDispatcher.instance.onError;
    PlatformDispatcher.instance.onError = (error, stack) {
      unawaited(capture(error, stack));
      return previousPlatform?.call(error, stack) ?? false;
    };
  }
  static Future<void> capture(Object error, StackTrace stack) async {
    if (_busy || !Platform.isAndroid) return;
    _busy = true;
    CloudBoxApi? api;
    try {
      final account = await Storage.load();
      if (account == null) return;
      final key = _key(account);
      if (await _prefs.getBool('diagnostics_$key') != true) return;
      final now = DateTime.now().millisecondsSinceEpoch;
      final last = await _prefs.getInt('diagnostics_last_$key') ?? 0;
      if (now - last < const Duration(minutes: 20).inMilliseconds) return;
      final current = await Storage.load();
      if (current == null || _key(current) != key || current.password != account.password) return;
      if (await _prefs.getBool('diagnostics_$key') != true) return;
      api = CloudBoxApi(account.server, account.user, account.password);
      if (api.insecure) return;
      await _prefs.setInt('diagnostics_last_$key', now);
      await api.reportDiagnostic(diagnosticMetadata(error, stack)).timeout(const Duration(seconds: 3));
    } catch (_) {
      // Reporting must not cause another report or interrupt normal application work.
    } finally {
      api?.close();
      _busy = false;
    }
  }
}
