import 'package:flutter/material.dart';

import 'dart:io';

import 'package:path_provider/path_provider.dart';

import '../api.dart';
import '../autoupload.dart';
import '../storage.dart';
import '../background.dart';
import '../background_notifications.dart';
import '../offline.dart';
import '../archive_operations.dart';
import '../fcm_push.dart';
import '../diagnostics.dart';
import 'fcm_settings.dart';
import 'login.dart';
import '../upload_queue.dart';
import '../local_sign_out.dart';
import 'transfers.dart';

/// Настройки: учётная запись, место, автозагрузка фото, выход.
class SettingsScreen extends StatefulWidget {
  const SettingsScreen({super.key, required this.api});
  final CloudBoxApi api;
  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  User? _me;
  bool _auto = false;
  bool _notifications = false;
  bool _notificationBusy = false;
  bool _diagnostics = false;
  String? _status;

  @override
  void initState() {
    super.initState();
    widget.api
        .me()
        .then((u) => mounted ? setState(() => _me = u) : null)
        .catchError((_) {});
    AutoUpload.enabled().then(
      (v) => mounted ? setState(() => _auto = v) : null,
    );
    BackgroundNotifications.enabled().then(
      (v) => mounted ? setState(() => _notifications = v) : null,
    );
    Diagnostics.enabled().then(
      (v) => mounted ? setState(() => _diagnostics = v) : null,
    );
  }

  Future<void> _toggle(bool on) async {
    if (!on) {
      await AutoUpload.disable();
      try {
        await BackgroundUpload.cancel();
      } catch (_) {
        /* Disabled flag also stops the worker. */
      }
      if (mounted) setState(() => _auto = false);
      return;
    }
    final all = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Автозагрузка фото'),
        content: const Text(
          'Фото и видео будут загружаться в папку «Фото/Камера» при открытии и в фоне. Android: по Wi-Fi; на iOS условия и время выбирает система.\n\n'
          'Загрузить и уже снятые фото или только новые?',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('Отмена'),
          ),
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Только новые'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Все'),
          ),
        ],
      ),
    );
    if (all == null) return;
    if (!await AutoUpload.enable(allExisting: all)) {
      setState(
        () => _status =
            'Нет доступа к фото — разрешите его в настройках телефона',
      );
      return;
    }
    setState(() => _auto = true);
    try {
      await BackgroundUpload.schedule();
    } catch (_) {
      if (mounted) {
        setState(
          () => _status = 'Не удалось включить фоновый запуск. Выключите и снова включите автозагрузку.',
        );
      }
      return;
    }
    _run();
  }

  Future<void> _run() async {
    if (!mounted) return;
    setState(() => _status = 'Ищу новые фото…');
    try {
      final r = await AutoUpload.run(
        widget.api,
        status: (s) => mounted ? setState(() => _status = s) : null,
      );
      if (!mounted) return;
      setState(
        () => _status =
            r.message ??
            (r.uploaded + r.failed == 0
                ? 'Новых фото нет'
                : 'Загружено: ${r.uploaded}${r.failed > 0 ? ', не удалось: ${r.failed}' : ''}'),
      );
    } catch (e) {
      if (mounted) setState(() => _status = 'Загрузка остановлена: $e');
    }
  }

  Future<void> _logout() async {
    try {
      await localSignOut(
        clearCredentials: Storage.clear,
        cleanup: [
          () => UploadQueue.clearAccount(widget.api),
          () => Diagnostics.setEnabled(false),
          () => FcmPush.disable(accountApi: widget.api),
          () => widget.api.logoutSession().timeout(const Duration(seconds: 5)),
          () => BackgroundNotifications.setEnabled(false),
          AutoUpload.disable,
          BackgroundUpload.cancel,
          () => ArchiveOperations.clearAccount(widget.api),
          () async {
            final store = await OfflineStore.forAccount(
              widget.api.base.toString(),
              widget.api.user,
            );
            await store.clear();
          },
          () async {
            final cache = await getTemporaryDirectory();
            final previews = Directory(
              '${cache.path}/previews/${OfflineStore.accountKey(widget.api.base.toString(), widget.api.user)}',
            );
            if (await previews.exists()) await previews.delete(recursive: true);
          },
        ],
      );
    } catch (_) {
      if (mounted) {
        setState(
          () => _status =
              'Не удалось удалить локальные данные входа. Повторите выход.',
        );
      }
      return;
    }
    if (!mounted) return;
    Navigator.of(context).pushAndRemoveUntil(
      MaterialPageRoute(builder: (_) => const LoginScreen()),
      (_) => false,
    );
  }

  @override
  Widget build(BuildContext context) {
    final u = _me;
    return Scaffold(
      appBar: AppBar(title: const Text('Настройки')),
      body: ListView(
        children: [
          ListTile(
            leading: const Icon(Icons.person),
            title: Text(u?.username ?? widget.api.user),
            subtitle: Text(widget.api.base.toString()),
          ),
          if (u != null)
            ListTile(
              leading: const Icon(Icons.storage),
              title: Text(
                'Занято ${formatSize(u.usedBytes)}${u.quotaBytes > 0 ? ' из ${formatSize(u.quotaBytes)}' : ''}',
              ),
              subtitle: u.quotaBytes > 0
                  ? LinearProgressIndicator(
                      value: (u.usedBytes / u.quotaBytes)
                          .clamp(0, 1)
                          .toDouble(),
                    )
                  : null,
            ),
          if (widget.api.insecure)
            const ListTile(
              leading: Icon(Icons.warning, color: Colors.orange),
              title: Text('Подключение без HTTPS'),
              subtitle: Text(
                'Пароль и файлы передаются открытым текстом — используйте только в домашней сети',
              ),
            ),
          const Divider(),
          ListTile(
            leading: const Icon(Icons.swap_vert),
            title: const Text('Передачи и ограничения сети'),
            onTap: () => Navigator.of(context).push(
              MaterialPageRoute(
                builder: (_) => TransfersScreen(api: widget.api),
              ),
            ),
          ),
          const FcmSettings(),
          if (Platform.isAndroid)
            SwitchListTile(
              secondary: const Icon(Icons.bug_report_outlined),
              title: const Text('Автоматические отчёты об ошибках'),
              subtitle: const Text(
                'Тип сбоя и место в коде помогают исправлять приложение. Содержимое файлов, пароли и тексты ошибок не передаются.',
              ),
              value: _diagnostics,
              onChanged: (value) async {
                await Diagnostics.setEnabled(value);
                if (mounted) setState(() => _diagnostics = value);
              },
            ),
          if (BackgroundNotifications.supported)
            SwitchListTile(
              secondary: const Icon(Icons.notifications),
              title: const Text('Фоновые уведомления без Google'),
              subtitle: const Text(
                'Проверка примерно раз в 15 минут. В режиме сна возможна задержка. Первая проверка запоминает текущие уведомления.',
              ),
              value: _notifications,
              onChanged: _notificationBusy
                  ? null
                  : (value) async {
                      setState(() => _notificationBusy = true);
                      try {
                        final enabled =
                            await BackgroundNotifications.setEnabled(value);
                        if (mounted) {
                          setState(() {
                            _notifications = enabled;
                            _status = value && !enabled
                                ? 'Разрешите уведомления в настройках телефона.'
                                : null;
                          });
                        }
                      } catch (_) {
                        if (mounted) {
                          setState(
                            () => _status = 'Не удалось изменить фоновую проверку. Повторите попытку.',
                          );
                        }
                      } finally {
                        if (mounted) setState(() => _notificationBusy = false);
                      }
                    },
            ),
          SwitchListTile(
            secondary: const Icon(Icons.photo_library),
            title: const Text('Автозагрузка фото и видео'),
            subtitle: const Text(
              'При открытии и по расписанию ОС. Android: Wi-Fi. iOS: условия выбирает система. После принудительной остановки откройте приложение снова.',
            ),
            value: _auto,
            onChanged: _toggle,
          ),
          if (_auto)
            ListTile(
              leading: const Icon(Icons.sync),
              title: const Text('Загрузить сейчас'),
              onTap: _run,
            ),
          if (_status != null)
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16),
              child: Text(_status!),
            ),
          const Divider(),
          ListTile(
            leading: const Icon(Icons.logout),
            title: const Text('Выйти'),
            onTap: _logout,
          ),
        ],
      ),
    );
  }
}
