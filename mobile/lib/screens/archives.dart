import 'dart:io';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:open_filex/open_filex.dart';

import '../api.dart';
import '../archive_operations.dart';

Future<void> showArchiveCenter(
  BuildContext context,
  CloudBoxApi api, {
  Node? download,
  bool zip = false,
}) async {
  final center = await ArchiveOperations.forAccount(api);
  if (!context.mounted) return;
  Navigator.of(context)
      .push(MaterialPageRoute(builder: (_) => ArchivesScreen(center: center)));
  if (download != null) {
    center.download(download, zip: zip).catchError((Object e) {
      if (context.mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    });
  }
}

class ArchivesScreen extends StatefulWidget {
  final ArchiveOperations center;
  const ArchivesScreen({super.key, required this.center});
  @override
  State<ArchivesScreen> createState() => _ArchivesScreenState();
}

class _ArchivesScreenState extends State<ArchivesScreen> {
  List<File> _files = [];
  String? _error;
  ArchiveOperations get center => widget.center;
  @override
  void initState() {
    super.initState();
    center.addListener(_changed);
    _load();
  }

  @override
  void dispose() {
    center.removeListener(_changed);
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
    if (center.jobs.isNotEmpty && center.jobs.first.status != 'running') {
      _load();
    }
  }

  Future<void> _load() async {
    if (!await center.files.exists()) return;
    final result = await center.files
        .list(recursive: true, followLinks: false)
        .where((e) => e is File)
        .cast<File>()
        .toList();
    result.sort((a, b) => a.path.compareTo(b.path));
    if (mounted) setState(() => _files = result);
  }

  Future<void> _guard(Future<void> Function() action) async {
    try {
      await action();
    } catch (e) {
      if (mounted) setState(() => _error = e.toString());
    }
  }

  Future<void> _openZip(String path) async {
    final rows = await center.inspect(path);
    if (mounted) {
      await Navigator.of(context).push(
        MaterialPageRoute(
          builder: (_) =>
              ArchiveContents(center: center, path: path, rows: rows),
        ),
      );
    }
  }

  Future<void> _pickZip() async {
    final chosen = await FilePicker.pickFiles();
    if (chosen.isEmpty || chosen.first.path == null) return;
    await _openZip(chosen.first.path!);
  }

  Future<void> _create() async {
    final chosen = await FilePicker.pickFiles();
    if (chosen.isEmpty || !mounted) return;
    final config = await archiveOptions(context, 'Создать ZIP', 'Архив.zip');
    if (config == null) return;
    final sources = chosen.map((f) {
      if (f.path == null) throw StateError('Не удалось открыть ${f.name}');
      return <String, dynamic>{'name': f.name, 'path': f.path};
    }).toList();
    await center.create(sources, config.$1, config.$2);
  }

  @override
  Widget build(BuildContext context) => DefaultTabController(
    length: 2,
    child: Scaffold(
      appBar: AppBar(
        title: const Text('Архивы и операции'),
        bottom: const TabBar(
          tabs: [
            Tab(text: 'На устройстве'),
            Tab(text: 'Операции'),
          ],
        ),
      ),
      body: TabBarView(
        children: [
          ListView(
            padding: const EdgeInsets.all(16),
            children: [
              const Text(
                'Работа с ZIP без интернета. Результаты хранятся в CloudBox на этом устройстве и удаляются при выходе из аккаунта.',
              ),
              const SizedBox(height: 12),
              FilledButton.icon(
                onPressed: () => _guard(_pickZip),
                icon: const Icon(Icons.folder_zip_outlined),
                label: const Text('Открыть ZIP с телефона'),
              ),
              OutlinedButton.icon(
                onPressed: () => _guard(_create),
                icon: const Icon(Icons.archive_outlined),
                label: const Text('Создать ZIP из файлов'),
              ),
              if (_error != null)
                Text(
                  _error!,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
              if (center.jobs.any((j) => j.status == 'running')) ...[
                const SizedBox(height: 12),
                const LinearProgressIndicator(),
                const Text(
                  'Операция выполняется. Прогресс и отмена — во вкладке «Операции».',
                ),
              ],
              const SizedBox(height: 16),
              if (_files.isEmpty)
                const Text('Готовые файлы и архивы появятся здесь.'),
              for (final file in _files)
                ListTile(
                  leading: Icon(
                    file.path.toLowerCase().endsWith('.zip')
                        ? Icons.folder_zip_outlined
                        : Icons.insert_drive_file_outlined,
                  ),
                  title: Text(
                    file.path.substring(center.files.path.length + 1),
                  ),
                  subtitle: Text(formatSize(file.lengthSync())),
                  onTap: () => _guard(() async {
                    if (file.path.toLowerCase().endsWith('.zip')) {
                      await _openZip(file.path);
                    } else {
                      final result = await OpenFilex.open(file.path);
                      if (result.type != ResultType.done) {
                        throw StateError(result.message);
                      }
                    }
                  }),
                  trailing: IconButton(
                    tooltip: 'Сохранить в другую папку',
                    icon: const Icon(Icons.save_alt),
                    onPressed: () => _guard(() async {
                      bool saved;
                      if (Platform.isAndroid) {
                        saved =
                            await const MethodChannel(
                              'cloudbox/archive-export',
                            ).invokeMethod<bool>('save', {'path': file.path}) ??
                            false;
                      } else {
                        if (await file.length() > 64 * 1024 * 1024) {
                          final result = await OpenFilex.open(file.path);
                          if (result.type != ResultType.done) {
                            throw StateError(result.message);
                          }
                          return;
                        }
                        saved =
                            await FilePicker.saveFile(
                              fileName: file.uri.pathSegments.last,
                              bytes: await file.readAsBytes(),
                            ) !=
                            null;
                      }
                      if (context.mounted && saved) {
                        ScaffoldMessenger.of(context).showSnackBar(
                          const SnackBar(
                            content: Text('Файл сохранён в выбранную папку.'),
                          ),
                        );
                      }
                    }),
                  ),
                ),
            ],
          ),
          ListView(
            padding: const EdgeInsets.all(16),
            children: [
              const Text(
                'Можно покинуть этот экран. При закрытии приложения незавершённая операция будет отмечена как прерванная.',
              ),
              if (center.jobs.isEmpty)
                const Padding(
                  padding: EdgeInsets.all(24),
                  child: Text('Операций пока нет.'),
                ),
              for (final job in center.jobs)
                Card(
                  child: Padding(
                    padding: const EdgeInsets.all(16),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          job.title,
                          style: Theme.of(context).textTheme.titleMedium,
                        ),
                        const SizedBox(height: 8),
                        Text(
                          switch (job.status) {
                            'running' => 'Выполняется',
                            'completed' => 'Завершено',
                            'cancelled' => 'Отменено',
                            'interrupted' => 'Прервано',
                            _ => 'Не завершено',
                          },
                          style: TextStyle(
                            color: job.status == 'failed'
                                ? Theme.of(context).colorScheme.error
                                : null,
                          ),
                        ),
                        if (job.status == 'running') ...[
                          LinearProgressIndicator(value: job.progress),
                          TextButton(
                            onPressed: job.cancelled
                                ? null
                                : () => center.cancel(job),
                            child: const Text('Отменить'),
                          ),
                        ],
                        if (job.detail.isNotEmpty) SelectableText(job.detail),
                        if (job.results.isNotEmpty)
                          Text('Результаты: ${job.results.join(', ')}'),
                      ],
                    ),
                  ),
                ),
            ],
          ),
        ],
      ),
    ),
  );
}

Future<(String, String)?> archiveOptions(
  BuildContext context,
  String title,
  String initial,
) async {
  final text = TextEditingController(text: initial);
  var policy = 'both';
  final result = await showDialog<(String, String)>(
    context: context,
    builder: (ctx) => StatefulBuilder(
      builder: (ctx, setState) => AlertDialog(
        title: Text(title),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: text,
              decoration: const InputDecoration(labelText: 'Название'),
            ),
            const SizedBox(height: 16),
            DropdownButtonFormField<String>(
              initialValue: policy,
              decoration: const InputDecoration(
                labelText: 'Если имя совпадает',
              ),
              items: const [
                DropdownMenuItem(value: 'skip', child: Text('Пропустить')),
                DropdownMenuItem(value: 'replace', child: Text('Заменить')),
                DropdownMenuItem(
                  value: 'both',
                  child: Text('Сохранить обе версии'),
                ),
              ],
              onChanged: (v) => setState(() => policy = v!),
            ),
            if (policy == 'replace')
              const Text(
                'Существующие файлы с тем же именем будут заменены после проверки новых.',
              ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('Отмена'),
          ),
          FilledButton(
            onPressed: () {
              if (text.text.trim().isNotEmpty) {
                Navigator.pop(ctx, (text.text.trim(), policy));
              }
            },
            child: const Text('Продолжить'),
          ),
        ],
      ),
    ),
  );
  // Dispose after the dialog's exit animation releases its TextField.
  Future<void>.delayed(const Duration(seconds: 1), text.dispose);
  return result;
}

class ArchiveContents extends StatefulWidget {
  final ArchiveOperations center;
  final String path;
  final List<Map<String, dynamic>> rows;
  const ArchiveContents({
    super.key,
    required this.center,
    required this.path,
    required this.rows,
  });
  @override
  State<ArchiveContents> createState() => _ArchiveContentsState();
}

class _ArchiveContentsState extends State<ArchiveContents> {
  final selected = <String>{};
  String? error;
  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: const Text('Содержимое ZIP'),
      actions: [
        TextButton(
          onPressed: () => setState(() {
            final names = widget.rows
                .where((e) => e['directory'] != true)
                .map((e) => e['name'] as String)
                .toSet();
            if (selected.length == names.length) {
              selected.clear();
            } else {
              selected.addAll(names);
            }
          }),
          child: const Text('Все'),
        ),
      ],
    ),
    body: Column(
      children: [
        const Padding(
          padding: EdgeInsets.all(16),
          child: Text(
            'Выберите файлы для извлечения. CRC каждого выбранного файла проверяется до сохранения.',
          ),
        ),
        if (error != null)
          Text(
            error!,
            style: TextStyle(color: Theme.of(context).colorScheme.error),
          ),
        Expanded(
          child: ListView.builder(
            itemCount: widget.rows.length,
            itemBuilder: (ctx, i) {
              final row = widget.rows[i];
              if (row['directory'] == true) {
                return ListTile(
                  leading: const Icon(Icons.folder_outlined),
                  title: Text(row['name']),
                );
              }
              return CheckboxListTile(
                value: selected.contains(row['name']),
                title: Text(row['name']),
                subtitle: Text(formatSize(row['size'])),
                onChanged: (v) => setState(() {
                  if (v == true) {
                    selected.add(row['name']);
                  } else {
                    selected.remove(row['name']);
                  }
                }),
              );
            },
          ),
        ),
        SafeArea(
          child: Padding(
            padding: const EdgeInsets.all(12),
            child: FilledButton.icon(
              onPressed: selected.isEmpty
                  ? null
                  : () async {
                      final config = await archiveOptions(
                        context,
                        'Извлечь выбранные файлы',
                        'Извлечённые файлы',
                      );
                      if (config == null) return;
                      try {
                        final work = widget.center.extract(
                          widget.path,
                          selected,
                          config.$1,
                          config.$2,
                        );
                        if (context.mounted) Navigator.pop(context);
                        await work;
                      } catch (e) {
                        if (mounted) setState(() => error = e.toString());
                      }
                    },
              icon: const Icon(Icons.unarchive_outlined),
              label: Text('Извлечь (${selected.length})'),
            ),
          ),
        ),
      ],
    ),
  );
}
