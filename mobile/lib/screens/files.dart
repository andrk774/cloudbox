import 'dart:async';
import 'dart:io';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';

import '../api.dart';
import '../offline.dart';
import '../storage.dart';
import '../fcm_push.dart';
import 'offline.dart';
import 'settings.dart';
import 'ai_summary.dart';
import 'archives.dart';
import 'transfers.dart';
import '../upload_queue.dart';
import 'file_preview.dart';

/// Содержимое папки (parent == null — корень).
class FilesScreen extends StatefulWidget {
  const FilesScreen({super.key, required this.api, this.parent, this.title});
  final CloudBoxApi api;
  final String? parent;
  final String? title;

  @override
  State<FilesScreen> createState() => _FilesScreenState();
}

class _FilesScreenState extends State<FilesScreen> with WidgetsBindingObserver {
  Timer? _rightsCheck;
  int _listingGeneration = 0;
  bool _shared = false;
  int _searchGeneration = 0;
  Listing? _listing;
  String? _error;
  String _query = '';
  List<Node>? _found;
  bool _aiAvailable = false;

  CloudBoxApi get api => widget.api;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    if (widget.parent == null) FcmPush.resume().ignore();
    _load();
    api.aiAvailable().then((value) {
      if (mounted) setState(() => _aiAvailable = value);
    });
  }

  @override
  void dispose() {
    _rightsCheck?.cancel();
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _rightsCheck?.cancel();
    if (state == AppLifecycleState.resumed) _refreshShared();
  }

  void _scheduleRightsCheck() {
    _rightsCheck?.cancel();
    final status = WidgetsBinding.instance.lifecycleState;
    if (status != null && status != AppLifecycleState.resumed) return;
    if ((_found != null && _shared) || _listing?.shared == true) {
      _rightsCheck = Timer(const Duration(seconds: 15), _refreshShared);
    }
  }

  void _refreshShared() {
    if (!mounted) return;
    if (_listing?.shared == true) _loadListing();
    if (_found != null && _shared) _runSearch(_query, true);
  }

  Future<void> _load() async {
    if (_found != null) {
      await _runSearch(_query, _shared);
      return;
    }
    await _loadListing();
  }

  Future<void> _loadListing() async {
    final ticket = ++_listingGeneration;
    try {
      final l = await api.list(widget.parent);
      if (mounted && ticket == _listingGeneration) {
        setState(() {
          _listing = l;
          _error = null;
        });
      }
    } on ApiException catch (e) {
      if (mounted && ticket == _listingGeneration) {
        setState(() {
          _error = e.message;
          if (_listing?.shared == true) _listing = null;
        });
      }
    } finally {
      if (mounted && ticket == _listingGeneration) _scheduleRightsCheck();
    }
  }

  void _toast(String m) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(m)));

  Future<void> _offlineFiles() async {
    final store = await OfflineStore.forAccount(api.base.toString(), api.user);
    if (!mounted) return;
    Navigator.of(context)
        .push(MaterialPageRoute(builder: (_) => OfflineScreen(store: store)));
  }

  Future<void> _saveOffline(Node n) async {
    try {
      _toast('Сохраняю «${n.name}»…');
      final store = await OfflineStore.forAccount(
        api.base.toString(),
        api.user,
      );
      final bytes = await api.download(n.id);
      final account = await Storage.load();
      if (!mounted ||
          account == null ||
          CloudBoxApi.normalizeServer(account.server) != api.base ||
          account.user != api.user) {
        await bytes.listen((_) {}).cancel();
        return;
      }
      await store.save(n, bytes);
      if (mounted) _toast('«${n.name}» доступен без интернета');
    } catch (e) {
      if (mounted) _toast('Не удалось сохранить: $e');
    }
  }

  Future<String?> _ask(String title, String label, [String value = '']) {
    final c = TextEditingController(text: value);
    return showDialog<String>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(title),
        content: TextField(
          controller: c,
          autofocus: true,
          decoration: InputDecoration(labelText: label),
          onSubmitted: (v) => Navigator.pop(ctx, v),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('Отмена'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, c.text),
            child: const Text('OK'),
          ),
        ],
      ),
    );
  }

  Future<void> _open(Node n) async {
    if (n.e2e) {
      _toast(
        'Зашифрованные (E2E) папки открываются в веб-версии CloudBox: расшифровка в приложении пока не поддерживается',
      );
      return;
    }
    if (n.isDir) {
      await Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => FilesScreen(api: api, parent: n.id, title: n.name),
        ),
      );
      if (mounted && _shared && _found != null) await _load();
      return;
    }
    if (n.name.toLowerCase().endsWith('.zip')) {
      await showArchiveCenter(context, api, download: n);
      return;
    }
    await Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => FilePreviewScreen(api: api, node: n),
      ),
    );
  }

  Future<void> _upload() async {
    final res = await FilePicker.pickFiles(); // пустой список — пользователь отменил выбор
    final queue = await UploadQueue.forAccount(api);
    for (final pf in res) {
      if (pf.path == null) continue;
      try {
        await queue.enqueue(File(pf.path!), pf.name, widget.parent);
      } catch (_) {
        if (mounted) _toast('Не удалось добавить «${pf.name}» в очередь');
      }
    }
    if (!mounted) return;
    await Navigator.of(
      context,
    ).push(MaterialPageRoute<void>(builder: (_) => TransfersScreen(api: api)));
    if (mounted) _load();
  }

  Future<void> _newFolder() async {
    final name = (await _ask('Новая папка', 'Название'))?.trim();
    if (name == null || name.isEmpty) return;
    try {
      await api.mkdir(widget.parent, name);
      _load();
    } on ApiException catch (e) {
      _toast(e.message);
    }
  }

  void _menu(Node n) {
    showModalBottomSheet<void>(
      context: context,
      builder: (ctx) => SafeArea(
        child: Wrap(
          children: [
            ListTile(
              title: Text(
                n.name,
                style: const TextStyle(fontWeight: FontWeight.w600),
              ),
            ),
            if (!n.e2e)
              ListTile(
                leading: const Icon(Icons.download_outlined),
                title: Text(
                  n.isDir
                      ? 'Скачать проверенный ZIP'
                      : 'Скачать с проверкой SHA-256',
                ),
                onTap: () {
                  Navigator.pop(ctx);
                  showArchiveCenter(context, api, download: n, zip: n.isDir);
                },
              ),
            if (_aiAvailable && !n.isDir && !n.e2e)
              ListTile(
                leading: const Icon(Icons.auto_awesome),
                title: const Text('Пересказать с ИИ'),
                onTap: () {
                  Navigator.pop(context);
                  Navigator.of(context).push(
                    MaterialPageRoute(
                      builder: (_) => AiSummaryScreen(api: api, node: n),
                    ),
                  );
                },
              ),
            if (!n.isDir && !n.e2e)
              ListTile(
                leading: const Icon(Icons.offline_pin),
                title: const Text('Сохранить без интернета'),
                onTap: () {
                  Navigator.pop(ctx);
                  _saveOffline(n);
                },
              ),
            if (!n.e2e)
              ListTile(
                leading: const Icon(Icons.open_in_new),
                title: const Text('Открыть'),
                onTap: () {
                  Navigator.pop(ctx);
                  _open(n);
                },
              ),
            if (n.canWrite ?? (_found != null || (_listing?.canWrite ?? false)))
              ListTile(
                leading: const Icon(Icons.edit),
                title: const Text('Переименовать'),
                onTap: () async {
                  Navigator.pop(ctx);
                  final name = (await _ask(
                    'Переименовать',
                    'Новое имя',
                    n.name,
                  ))?.trim();
                  if (name == null || name.isEmpty || name == n.name) return;
                  try {
                    await api.rename(n.id, name);
                    _load();
                  } on ApiException catch (e) {
                    _toast(e.message);
                  }
                },
              ),
            if (n.canWrite ?? (_found != null || (_listing?.canWrite ?? false)))
              ListTile(
                leading: const Icon(Icons.delete_outline),
                title: const Text('Удалить'),
                onTap: () async {
                  Navigator.pop(ctx);
                  try {
                    await api.trash(n.id);
                    _toast('«${n.name}» — в корзине');
                    _load();
                  } on ApiException catch (e) {
                    _toast(e.message);
                  }
                },
              ),
          ],
        ),
      ),
    );
  }

  Widget _leading(Node n) {
    if (n.isDir) {
      return Icon(
        n.e2e ? Icons.lock : Icons.folder,
        color: n.e2e ? Colors.teal : Colors.amber.shade700,
        size: 36,
      );
    }
    if (n.hasThumb) {
      return ClipRRect(
        borderRadius: BorderRadius.circular(6),
        child: Image.network(
          api.thumbUrl(n.id, 128).toString(),
          headers: api.authHeaders,
          width: 40,
          height: 40,
          fit: BoxFit.cover,
          errorBuilder: (_, _, _) => const Icon(Icons.image, size: 36),
        ),
      );
    }
    return const Icon(Icons.insert_drive_file_outlined, size: 36);
  }

  Future<void> _search() async {
    var query = _query;
    var shared = _shared;
    final accepted = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, update) => AlertDialog(
          title: const Text('Поиск файлов'),
          content: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextFormField(
                  initialValue: query,
                  autofocus: true,
                  decoration: const InputDecoration(
                    labelText: 'Имя или текст внутри файла',
                  ),
                  onChanged: (v) => query = v,
                  onFieldSubmitted: (_) => Navigator.pop(ctx, true),
                ),
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Доступные мне'),
                  subtitle: Text(
                    shared
                        ? 'Общие файлы других пользователей'
                        : 'Поиск в моих файлах',
                  ),
                  value: shared,
                  onChanged: (v) => update(() => shared = v),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('Отмена'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Найти'),
            ),
          ],
        ),
      ),
    );
    if (!mounted || accepted != true || query.trim().isEmpty) return;
    await _runSearch(query.trim(), shared);
  }

  Future<void> _runSearch(String query, bool shared) async {
    final ticket = ++_searchGeneration;
    try {
      final result = await api.search(query, shared: shared);
      if (!mounted || ticket != _searchGeneration) return;
      setState(() {
        _query = query;
        _shared = shared;
        _found = result;
      });
    } on ApiException catch (e) {
      if (!mounted || ticket != _searchGeneration) return;
      if (_found != null) setState(() => _found = []);
      _toast(e.message);
    } finally {
      if (mounted && ticket == _searchGeneration) _scheduleRightsCheck();
    }
  }

  String _details(Node node) {
    if (node.e2e) return 'зашифрованная папка — откройте в веб-версии';
    final ref = node.id.length > 8 ? node.id.substring(0, 8) : node.id;
    return [
      if (node.owner != null)
        '${node.owner} · $ref · ${node.canWrite == true ? "изменение" : "просмотр"}',
      if (node.snippet != null) node.snippet!,
      node.isDir
          ? 'папка'
          : '${formatSize(node.size)} · ${_date(node.updatedAt)}',
    ].join('\n');
  }

  @override
  Widget build(BuildContext context) {
    final items = _found ?? _listing?.items;
    final canWrite = _listing?.canWrite ?? false;
    return Scaffold(
      appBar: AppBar(
        title: Text(
          _found == null
              ? (widget.title ?? 'Все файлы')
              : (_shared ? 'Доступные мне · $_query' : 'Мои файлы · $_query'),
        ),
        actions: [
          IconButton(
            icon: const Icon(Icons.swap_vert),
            tooltip: 'Передачи',
            onPressed: () async {
              await Navigator.of(context).push(
                MaterialPageRoute<void>(
                  builder: (_) => TransfersScreen(api: api),
                ),
              );
              if (mounted) _load();
            },
          ),
          IconButton(
            icon: const Icon(Icons.folder_zip_outlined),
            tooltip: 'Архивы и операции',
            onPressed: () => showArchiveCenter(context, api),
          ),
          IconButton(
            icon: const Icon(Icons.offline_pin),
            tooltip: 'Без интернета',
            onPressed: _offlineFiles,
          ),
          IconButton(
            icon: Icon(_found != null ? Icons.close : Icons.search),
            tooltip: 'Поиск',
            onPressed: _found != null
                ? () => setState(() {
                    ++_searchGeneration;
                    _found = null;
                    _scheduleRightsCheck();
                    _query = '';
                  })
                : _search,
          ),
          if (widget.parent == null)
            IconButton(
              icon: const Icon(Icons.settings),
              tooltip: 'Настройки',
              onPressed: () => Navigator.of(context).push(
                MaterialPageRoute(builder: (_) => SettingsScreen(api: api)),
              ),
            ),
        ],
      ),
      floatingActionButton: canWrite && _found == null
          ? FloatingActionButton(
              key: const Key('add'),
              tooltip: 'Добавить файл или папку',
              onPressed: () => showModalBottomSheet<void>(
                context: context,
                builder: (ctx) => SafeArea(
                  child: Wrap(
                    children: [
                      ListTile(
                        leading: const Icon(Icons.upload_file),
                        title: const Text('Загрузить файлы'),
                        onTap: () {
                          Navigator.pop(ctx);
                          _upload();
                        },
                      ),
                      ListTile(
                        leading: const Icon(Icons.create_new_folder),
                        title: const Text('Новая папка'),
                        onTap: () {
                          Navigator.pop(ctx);
                          _newFolder();
                        },
                      ),
                    ],
                  ),
                ),
              ),
              child: const Icon(Icons.add),
            )
          : null,
      body: _error != null && items == null
          ? Center(
              child: Padding(
                padding: const EdgeInsets.all(24),
                child: Text(_error!, textAlign: TextAlign.center),
              ),
            )
          : items == null
          ? const Center(child: CircularProgressIndicator())
          : RefreshIndicator(
              onRefresh: _load,
              child: ListView(
                physics: const AlwaysScrollableScrollPhysics(),
                children: [
                  if (items.isEmpty)
                    Padding(
                      padding: const EdgeInsets.all(48),
                      child: Text(
                        _found != null ? 'Ничего не найдено' : 'Папка пуста',
                        textAlign: TextAlign.center,
                      ),
                    ),
                  for (final n in items)
                    ListTile(
                      leading: _leading(n),
                      title: Text(
                        n.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                      subtitle: Text(
                        _details(n),
                        maxLines: 4,
                        overflow: TextOverflow.ellipsis,
                      ),
                      onTap: () => _open(n),
                      onLongPress: () => _menu(n),
                      trailing: IconButton(
                        icon: const Icon(Icons.more_vert),
                        tooltip: 'Действия с файлом',
                        onPressed: () => _menu(n),
                      ),
                    ),
                ],
              ),
            ),
    );
  }
}

String _date(DateTime d) {
  final l = d.toLocal();
  String two(int v) => v.toString().padLeft(2, '0');
  return '${two(l.day)}.${two(l.month)}.${l.year} ${two(l.hour)}:${two(l.minute)}';
}
