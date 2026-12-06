import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';

import '../fcm_push.dart';

class FcmSettings extends StatefulWidget {
  const FcmSettings({super.key});
  @override
  State<FcmSettings> createState() => _FcmSettingsState();
}

class _FcmSettingsState extends State<FcmSettings> {
  bool _enabled = false, _busy = false;
  String _status = 'FCM выключен';
  Timer? _timer;
  @override
  void initState() {
    super.initState();
    _load();
    _timer = Timer.periodic(const Duration(seconds: 3), (_) => _load());
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    final enabled = await FcmPush.enabled(), status = await FcmPush.status();
    if (mounted) {
      setState(() {
        _enabled = enabled;
        _status = status;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    if (!Platform.isAndroid) return const SizedBox.shrink();
    return Column(
      children: [
        SwitchListTile(
          secondary: const Icon(Icons.notifications_active),
          title: const Text('Быстрые push через Firebase'),
          subtitle: Text(_status),
          value: _enabled,
          onChanged: _busy
              ? null
              : (value) async {
                  setState(() => _busy = true);
                  try {
                    await FcmPush.setEnabled(value);
                  } catch (_) {
                    if (context.mounted) {
                      ScaffoldMessenger.of(context).showSnackBar(
                        const SnackBar(
                          content: Text(
                            'FCM недоступен. Проверьте разрешения и Google Play Services. Фоновая проверка без Google остаётся доступной.',
                          ),
                        ),
                      );
                    }
                  } finally {
                    if (mounted) setState(() => _busy = false);
                    await _load();
                  }
                },
        ),
        if (_enabled)
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 16),
            child: OutlinedButton.icon(
              icon: const Icon(Icons.send),
              label: const Text('Отправить тестовый push'),
              onPressed: _busy
                  ? null
                  : () async {
                      setState(() => _busy = true);
                      try {
                        await FcmPush.test();
                        if (context.mounted) {
                          ScaffoldMessenger.of(context).showSnackBar(
                            const SnackBar(
                              content: Text(
                                'Firebase принял сообщение. Дождитесь уведомления на телефоне.',
                              ),
                            ),
                          );
                        }
                      } catch (e) {
                        if (context.mounted) {
                          ScaffoldMessenger.of(context)
                              .showSnackBar(SnackBar(content: Text('$e')));
                        }
                      } finally {
                        if (mounted) setState(() => _busy = false);
                      }
                    },
            ),
          ),
        const Padding(
          padding: EdgeInsets.fromLTRB(16, 4, 16, 12),
          child: Text(
            'FCM требует Google Play Services. Без них используйте фоновую проверку ниже. Содержимое файлов и сообщений через Firebase не передаётся.',
          ),
        ),
      ],
    );
  }
}
