import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:path_provider/path_provider.dart';
import 'package:open_filex/open_filex.dart';
import 'package:pdfrx/pdfrx.dart';
import 'package:share_plus/share_plus.dart';

import '../api.dart';
import '../offline.dart';
import '../storage.dart';
import '../preview_download.dart';
import '../text_preview.dart';

class FilePreviewScreen extends StatefulWidget {
  final CloudBoxApi api;
  final Node node;
  const FilePreviewScreen({super.key, required this.api, required this.node});
  @override
  State<FilePreviewScreen> createState() => _FilePreviewScreenState();
}

class _FilePreviewScreenState extends State<FilePreviewScreen> {
  File? file, stateFile;
  String? error;
  int generation = 0, offset = 0, pdfPage = 1;
  int readGeneration = 0;
  double savedScroll = 0;
  Timer? scrollTimer;
  List<int> history = [];
  TextSlice? slice;
  final query = TextEditingController();
  final scroll = ScrollController();
  final pdf = PdfViewerController();
  late final searcher = PdfTextSearchSession(pdf)..addListener(_refresh);
  Future<void> writes = Future.value();
  bool busy = true, searching = false;
  double progress = 0;
  bool get isPdf =>
      widget.node.mime == 'application/pdf' ||
      widget.node.name.toLowerCase().endsWith('.pdf');
  bool get isText => textPreviewSupported(widget.node.mime, widget.node.name);
  @override
  void initState() {
    super.initState();
    scroll.addListener(() {
      savedScroll = scroll.offset;
      scrollTimer?.cancel();
      scrollTimer = Timer(const Duration(milliseconds: 200), _saveState);
    });
    _load();
  }

  void _refresh() {
    if (mounted) setState(() {});
  }

  Future<bool> _current(int ticket) async {
    final account = await Storage.load();
    return mounted &&
        generation == ticket &&
        account != null &&
        account.user == widget.api.user &&
        CloudBoxApi.normalizeServer(account.server) == widget.api.base;
  }

  Future<void> _load() async {
    final ticket = ++generation;
    setState(() {
      busy = true;
      error = null;
      progress = 0;
      file = null;
    });
    try {
      final temp = await getTemporaryDirectory();
      final key = OfflineStore.accountKey(
        widget.api.base.toString(),
        widget.api.user,
      );
      final directory = Directory('${temp.path}/previews/$key');
      final nodeKey = OfflineStore.accountKey(
        widget.node.id,
        widget.node.updatedAt.toIso8601String(),
      );
      stateFile = File('${directory.path}/$nodeKey-state.json');
      if (await stateFile!.exists()) {
        try {
          final saved = jsonDecode(await stateFile!.readAsString());
          offset = saved['offset'] ?? 0;
          pdfPage = saved['pdfPage'] ?? 1;
          query.text = saved['query'] ?? '';
          savedScroll = (saved['scroll'] as num?)?.toDouble() ?? 0;
        } catch (_) {}
      }
      if (!await _current(ticket)) return;
      await openDownloadedPreview(
        node: widget.node,
        bytes: await widget.api.download(widget.node.id),
        directory: directory,
        accountIsCurrent: () => _current(ticket),
        onProgress: (value) {
          if (mounted && ticket == generation) setState(() => progress = value);
        },
        open: (path) async {
          if (!await _current(ticket)) throw const PreviewCancelled();
          file = File(path);
          if (isText) {
            try {
              slice = await readTextSlice(file!, offset);
            } on FormatException catch (e) {
              // Retain the downloaded file for Share/Open in another app.
              error = e.message;
            }
          }
          if (!await _current(ticket)) {
            file = null;
            slice = null;
            throw const PreviewCancelled();
          }
          setState(() {
            busy = false;
          });
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted && ticket == generation && scroll.hasClients) {
              scroll.jumpTo(
                savedScroll.clamp(0, scroll.position.maxScrollExtent),
              );
            }
          });
        },
      );
    } catch (e) {
      if (mounted && ticket == generation) {
        setState(() {
          error = e is FormatException
              ? e.message
              : 'Не удалось открыть файл. Проверьте подключение и повторите.';
          busy = false;
        });
      }
    }
  }

  void _saveState() {
    final target = stateFile;
    if (target == null) return;
    final data = jsonEncode({
      'offset': offset,
      'pdfPage': pdfPage,
      'query': query.text,
      'scroll': savedScroll,
    });
    final ticket = generation;
    writes = writes.catchError((_) {}).then((_) async {
      if (await _current(ticket)) {
        await target.parent.create(recursive: true);
        await target.writeAsString(data);
      }
    });
  }

  Future<void> _page(int target, {bool record = true}) async {
    final ticket = generation;
    final readTicket = ++readGeneration;
    try {
      final next = await readTextSlice(file!, target);
      if (!await _current(ticket) || readTicket != readGeneration) return;
      setState(() {
        if (record) history.add(offset);
        offset = target;
        slice = next;
        searching = false;
      });
      if (scroll.hasClients) scroll.jumpTo(0);
      _saveState();
    } catch (_) {
      if (mounted && readTicket == readGeneration) {
        setState(() => error = 'Не удалось прочитать следующую часть');
      }
    }
  }

  Future<void> _find() async {
    _saveState();
    if (isPdf) {
      searcher.startTextSearch(query.text, searchImmediately: true);
      return;
    }
    if (!isText || file == null || query.text.isEmpty) return;
    final ticket = generation;
    final readTicket = ++readGeneration;
    final needle = query.text;
    setState(() => searching = true);
    try {
      final position = await findTextPage(
        file!,
        needle,
        isCurrent: () async =>
            readTicket == readGeneration && await _current(ticket),
      );
      if (!await _current(ticket) || readTicket != readGeneration) return;
      if (position != null) {
        await _page(position);
        return;
      }
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(const SnackBar(content: Text('Совпадений нет')));
      }
    } catch (_) {
      if (mounted && readTicket == readGeneration) {
        setState(() => error = 'Поиск не выполнен');
      }
    } finally {
      if (mounted && generation == ticket && readTicket == readGeneration) {
        setState(() => searching = false);
      }
    }
  }

  Future<void> _action(String action) async {
    if (file == null || !await _current(generation)) return;
    try {
      if (action == 'open') {
        final result = await OpenFilex.open(file!.path);
        if (result.type != ResultType.done) {
          throw StateError('Нет приложения для этого файла');
        }
      } else if (action == 'share') {
        if (!mounted) return;
        final box = context.findRenderObject() as RenderBox?;
        await SharePlus.instance.share(
          ShareParams(
            files: [XFile(file!.path)],
            fileNameOverrides: [
              widget.node.name.replaceAll(RegExp(r'[/\\]'), '_'),
            ],
            sharePositionOrigin: box == null
                ? null
                : box.localToGlobal(Offset.zero) & box.size,
          ),
        );
      } else {
        final store = await OfflineStore.forAccount(
          widget.api.base.toString(),
          widget.api.user,
        );
        await store.save(widget.node, file!.openRead());
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(content: Text('Файл сохранён без интернета')),
          );
        }
      }
    } catch (_) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('Не удалось выполнить действие. Повторите попытку.'),
          ),
        );
      }
    }
  }

  @override
  void dispose() {
    generation++;
    readGeneration++;
    scrollTimer?.cancel();
    searcher.dispose();
    query.dispose();
    scroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: Text(widget.node.name),
      actions: [
        PopupMenuButton<String>(
          onSelected: _action,
          itemBuilder: (_) => const [
            PopupMenuItem(value: 'save', child: Text('Скачать без интернета')),
            PopupMenuItem(value: 'share', child: Text('Поделиться')),
            PopupMenuItem(value: 'open', child: Text('Открыть в…')),
          ],
        ),
      ],
    ),
    body: Column(
      children: [
        Padding(
          padding: const EdgeInsets.all(8),
          child: Text('${formatSize(widget.node.size)} · ${widget.node.mime}'),
        ),
        if (busy)
          LinearProgressIndicator(value: progress == 0 ? null : progress),
        if (error != null)
          Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              children: [
                Text(error!),
                TextButton(onPressed: _load, child: const Text('Повторить')),
              ],
            ),
          ),
        if (!busy && error == null && (isText || isPdf))
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12),
            child: Row(
              children: [
                Expanded(
                  child: TextField(
                    controller: query,
                    maxLength: 512,
                    decoration: const InputDecoration(
                      labelText: 'Поиск в документе',
                      counterText: '',
                    ),
                    onSubmitted: (_) => _find(),
                    onChanged: (_) {
                      readGeneration++;
                      setState(() => searching = false);
                      _saveState();
                    },
                  ),
                ),
                IconButton(
                  onPressed: searching ? null : _find,
                  icon: const Icon(Icons.search),
                  tooltip: 'Найти',
                ),
                if (isPdf)
                  IconButton(
                    onPressed: searcher.matches.isEmpty
                        ? null
                        : () => searcher.goToNextMatch(),
                    icon: const Icon(Icons.navigate_next),
                    tooltip: 'Следующее совпадение',
                  ),
              ],
            ),
          ),
        if (isPdf && searcher.matches.isNotEmpty)
          Text('Совпадений: ${searcher.matches.length}'),
        Expanded(
          child: busy
              ? const Center(child: CircularProgressIndicator())
              : file == null || error != null
              ? const SizedBox()
              : widget.node.isImage
              ? InteractiveViewer(
                  minScale: 1,
                  maxScale: 5,
                  child: Center(
                    child: Image.file(
                      file!,
                      fit: BoxFit.contain,
                      errorBuilder: (_, _, _) =>
                          const Text('Формат изображения недоступен'),
                    ),
                  ),
                )
              : isPdf
              ? PdfViewer.file(
                  file!.path,
                  controller: pdf,
                  initialPageNumber: pdfPage,
                  params: PdfViewerParams(
                    onPageChanged: (page) {
                      pdfPage = page ?? 1;
                      _saveState();
                    },
                    onViewerReady: (_, _) {
                      if (query.text.isNotEmpty) {
                        searcher.startTextSearch(query.text);
                      }
                    },
                    pagePaintCallbacks: [searcher.pageTextMatchPaintCallback],
                  ),
                )
              : isText
              ? SingleChildScrollView(
                  key: PageStorageKey(widget.node.id),
                  controller: scroll,
                  padding: const EdgeInsets.all(16),
                  child: SelectableText(
                    slice?.text.isEmpty == true
                        ? 'Файл пуст'
                        : slice?.text ?? '',
                  ),
                )
              : const Center(
                  child: Text(
                    'Предпросмотр этого формата недоступен. Используйте «Открыть в…».',
                  ),
                ),
        ),
        if (isText && slice != null)
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              TextButton(
                onPressed: history.isEmpty
                    ? null
                    : () {
                        final previous = history.removeLast();
                        _page(previous, record: false);
                      },
                child: const Text('Назад'),
              ),
              Text('${formatSize(offset)} / ${formatSize(widget.node.size)}'),
              TextButton(
                onPressed: slice!.more ? () => _page(slice!.next) : null,
                child: const Text('Далее'),
              ),
            ],
          ),
      ],
    ),
  );
}
