// Клиент REST API CloudBox. Чистый Dart (без Flutter) — тестируется без устройства.
//
// Авторизация — Basic с паролем приложения (Настройки CloudBox → Пароли приложений):
// работает и при включённой двухфакторной аутентификации, отзывается на сайте в один клик.
import 'dart:async';
import 'dart:convert';
import 'dart:math';
import 'dart:typed_data';

import 'package:http/http.dart' as http;

import 'verified_download.dart';

class ApiException implements Exception {
  final int status;
  final String message;
  ApiException(this.status, this.message);
  bool get unauthorized => status == 401;
  @override
  String toString() => message;
}

class User {
  final int id;
  final String username;
  final bool isAdmin;
  final int usedBytes;
  final int quotaBytes;
  User({
    required this.id,
    required this.username,
    required this.isAdmin,
    required this.usedBytes,
    required this.quotaBytes,
  });
}

class Node {
  final String id;
  final String? parentId;
  final String name;
  final bool isDir;
  final int size;
  final String mime;
  final DateTime updatedAt;
  final bool e2e; // зашифрованная папка: её открывает только веб-интерфейс
  final bool favorite;
  final String? owner;
  final bool? canWrite;
  final String? snippet;
  Node({
    required this.id,
    this.parentId,
    required this.name,
    required this.isDir,
    required this.size,
    required this.mime,
    required this.updatedAt,
    this.e2e = false,
    this.favorite = false,
    this.owner,
    this.canWrite,
    this.snippet,
  });

  factory Node.fromJson(Map<String, dynamic> j) => Node(
    id: j['id'] as String,
    parentId: j['parent_id'] as String?,
    name: j['name'] as String,
    isDir: j['is_dir'] as bool? ?? false,
    size: (j['size'] as num?)?.toInt() ?? 0,
    mime: j['mime'] as String? ?? '',
    updatedAt:
        DateTime.tryParse(j['updated_at'] as String? ?? '') ??
        DateTime.fromMillisecondsSinceEpoch(0),
    e2e: j['e2e'] as bool? ?? false,
    favorite: j['favorite'] as bool? ?? false,
    owner: j['owner'] as String?,
    canWrite: j['can_write'] as bool?,
    snippet: j['snippet'] as String?,
  );

  bool get isImage => mime.startsWith('image/');
  bool get isVideo => mime.startsWith('video/');
  bool get hasThumb =>
      !isDir && !e2e && (isImage || isVideo || mime == 'application/pdf');
}

class Listing {
  final List<Node> items;
  final List<Node> breadcrumbs;
  final bool canWrite;
  final bool shared;
  Listing(this.items, this.breadcrumbs, this.canWrite, {this.shared = false});
}

const chunkSize = 8 << 20; // как в веб-интерфейсе и клиенте синхронизации

class CloudBoxApi {
  Future<void> reportDiagnostic(Map<String, Object> event) async {
    await _json('POST', '/api/diagnostics/events', body: event);
  }

  Future<bool> aiAvailable() async {
    try {
      return (await _json('GET', '/api/ai/status'))['text'] == true;
    } catch (_) {
      return false;
    }
  }

  Future<Map<String, dynamic>> aiSummary(
    String id, {
    required bool consent,
  }) async {
    if (!consent) {
      throw ApiException(422, 'Подтвердите отправку текста провайдеру ИИ');
    }
    final file = await _json('GET', '/api/files/$id');
    final random = Random.secure();
    final requestId = List.generate(
      24,
      (_) => random.nextInt(256).toRadixString(16).padLeft(2, '0'),
    ).join();
    return Map<String, dynamic>.from(
      await _json(
        'POST',
        '/api/files/$id/ai/summary',
        body: {
          'version_id': file['version_id'],
          'request_id': requestId,
          'consent': consent,
        },
      ),
    );
  }

  Future<bool> registerFcm(String token, String binding) async {
    final r = await _json(
      'POST',
      '/api/push/fcm/device',
      body: {'token': token, 'binding': binding},
    );
    return r['sender_configured'] == true;
  }

  Future<void> unregisterFcm(String token, String binding) async {
    await _json(
      'DELETE',
      '/api/push/fcm/device',
      body: {'token': token, 'binding': binding},
    );
  }

  Future<void> testFcm(String token, String binding) async {
    await _json(
      'POST',
      '/api/push/fcm/test',
      body: {'token': token, 'binding': binding},
    );
  }

  Future<void> receiptFcm(String token, String binding) async {
    await _json(
      'POST',
      '/api/push/fcm/receipt',
      body: {'token': token, 'binding': binding},
    );
  }

  final Uri base;
  final String user;
  final String _password;
  final http.Client _http;

  CloudBoxApi(String server, this.user, this._password, {http.Client? client})
    : base = normalizeServer(server),
      _http = client ?? http.Client();

  /// https://cloud.example.ru/ → https://cloud.example.ru; без схемы — https.
  static Uri normalizeServer(String s) {
    var t = s.trim();
    if (!t.startsWith('http://') && !t.startsWith('https://')) t = 'https://$t';
    while (t.endsWith('/')) {
      t = t.substring(0, t.length - 1);
    }
    final u = Uri.parse(t);
    if (u.host.isEmpty) throw ApiException(0, 'Неверный адрес сервера');
    return u;
  }

  bool get insecure => base.scheme == 'http';

  // Native Mango ID sessions and standalone application passwords share the
  // same encrypted credential storage; only the authorization header differs.
  Map<String, String> get authHeaders => {
    'Authorization': _password.startsWith('@bearer:')
        ? 'Bearer ${_password.substring(8)}'
        : 'Basic ${base64.encode(utf8.encode('$user:$_password'))}',
  };
  Future<void> logoutSession() async {
    if (_password.startsWith('@bearer:')) {
      await _json('POST', '/api/auth/logout');
    }
  }

  Uri url(String path, [Map<String, String>? query]) => base.replace(
    path: base.path + path,
    queryParameters: query == null || query.isEmpty ? null : query,
  );

  Future<dynamic> _json(
    String method,
    String path, {
    Map<String, String>? query,
    Object? body,
  }) async {
    final req = http.Request(method, url(path, query))
      ..headers.addAll(authHeaders);
    if (body != null) {
      req.headers['Content-Type'] = 'application/json';
      req.body = jsonEncode(body);
    }
    final resp = await http.Response.fromStream(await _send(req));
    return _decode(resp);
  }

  Future<http.StreamedResponse> _send(http.BaseRequest req) async {
    try {
      return await _http.send(req).timeout(const Duration(seconds: 60));
    } on TimeoutException {
      throw ApiException(0, 'Сервер не отвечает');
    } catch (e) {
      if (e is ApiException) rethrow;
      throw ApiException(0, 'Нет связи с сервером: $e');
    }
  }

  dynamic _decode(http.Response resp) {
    dynamic data;
    try {
      data = resp.body.isEmpty ? null : jsonDecode(utf8.decode(resp.bodyBytes));
    } catch (_) {
      data = null;
    }
    if (resp.statusCode >= 400) {
      final msg = data is Map && data['error'] is String
          ? data['error'] as String
          : resp.statusCode == 401
          ? 'Неверное имя пользователя или пароль приложения'
          : 'Ошибка сервера ${resp.statusCode}';
      final issues = data is Map && data['report'] is Map
          ? (data['report']['errors'] as List? ?? [])
          : const [];
      final detail = issues
          .take(100)
          .map((e) => '${e['path']}: ${e['reason']}')
          .join('\n');
      throw ApiException(
        resp.statusCode,
        detail.isEmpty ? msg : '$msg\n$detail',
      );
    }
    return data;
  }

  // ---------- профиль ----------
  Future<List<Map<String, dynamic>>> notifications() async {
    final data =
        await _json('GET', '/api/notifications') as Map<String, dynamic>;
    return (data['items'] as List? ?? []).cast<Map<String, dynamic>>();
  }

  Future<User> me() async {
    final d = await _json('GET', '/api/me') as Map<String, dynamic>;
    final u = d['user'] as Map<String, dynamic>;
    return User(
      id: (u['id'] as num).toInt(),
      username: u['username'] as String,
      isAdmin: u['is_admin'] as bool? ?? false,
      usedBytes: (d['used_bytes'] as num?)?.toInt() ?? 0,
      quotaBytes: (d['quota_bytes'] as num?)?.toInt() ?? 0,
    );
  }

  // ---------- файлы ----------
  Future<Listing> list(String? parent) async {
    final d = await _json(
      'GET',
      '/api/files',
      query: {'parent': ?parent},
    ) as Map<String, dynamic>;
    List<Node> nodes(String k) => ((d[k] as List?) ?? [])
        .map((e) => Node.fromJson(e as Map<String, dynamic>))
        .toList();
    return Listing(
      nodes('items'),
      nodes('breadcrumbs'),
      d['can_write'] as bool? ?? true,
      shared: d['shared_by'] != null,
    );
  }

  Future<List<Node>> search(String q, {bool shared = false}) async {
    final d = await _json(
      'GET',
      '/api/search',
      query: {'q': q, if (shared) 'scope': 'shared'},
    ) as List;
    final nodes = d.map((e) => Node.fromJson(e as Map<String, dynamic>));
    // Older servers ignored scope. Never label one's own files as shared.
    return nodes.where((n) => !shared || n.owner != null).toList();
  }

  Future<Node> mkdir(String? parent, String name) async => Node.fromJson(
    await _json(
      'POST',
      '/api/files/folder',
      body: {'parent': parent ?? '', 'name': name},
    ) as Map<String, dynamic>,
  );

  Future<Node> rename(String id, String name) async => Node.fromJson(
    await _json('PATCH', '/api/files/$id', body: {'name': name})
        as Map<String, dynamic>,
  );

  Future<void> trash(String id) => _json('DELETE', '/api/files/$id');

  Uri thumbUrl(String id, int size) =>
      url('/api/files/$id/thumb', {'s': '$size'});

  /// Скачивание потоком: chunks — части файла по мере поступления.
  Future<Stream<List<int>>> download(
    String id, {
    Future<void>? abortTrigger,
    void Function(int, int)? onProgress,
  }) async => (await _verifiedDownload(
    '/api/files/$id/content',
    abortTrigger: abortTrigger,
    onProgress: onProgress,
  )).bytes;

  Future<VerifiedDownload> downloadZip(
    String id, {
    Future<void>? abortTrigger,
    void Function(int, int)? onProgress,
  }) => _verifiedDownload(
    '/api/files/$id/zip',
    archive: true,
    abortTrigger: abortTrigger,
    onProgress: onProgress,
  );

  Future<VerifiedDownload> _verifiedDownload(
    String path, {
    bool archive = false,
    Future<void>? abortTrigger,
    void Function(int, int)? onProgress,
  }) async {
    final timeoutAbort = Completer<void>();
    final req =
        http.AbortableRequest(
            'GET',
            url(path),
            abortTrigger: Future.any([timeoutAbort.future, ?abortTrigger]),
          )
          ..followRedirects = false
          ..headers.addAll(authHeaders);
    final resp = await _http
        .send(req)
        .timeout(
          Duration(minutes: archive ? 16 : 1),
          onTimeout: () {
            timeoutAbort.complete();
            throw ApiException(0, 'Сервер не завершил подготовку файла');
          },
        );
    if (resp.statusCode >= 400) _decode(await http.Response.fromStream(resp));
    final checksum = resp.headers['x-checksum-sha256'] ?? '';
    final size = resp.contentLength;
    if (resp.statusCode != 200 ||
        size == null ||
        size < 0 ||
        !RegExp(r'^[a-fA-F0-9]{64}$').hasMatch(checksum) ||
        archive && resp.headers['x-cloudbox-archive-complete'] != 'true') {
      await resp.stream.listen((_) {}).cancel();
      throw const IntegrityException(
        'Сервер не подтвердил целостность файла. Обновите сервер CloudBox и повторите.',
      );
    }
    return VerifiedDownload(
      verifiedBytes(
        resp.stream,
        size: size,
        sha256Hex: checksum,
        onProgress: onProgress,
      ),
      size,
    );
  }

  /// Загрузка файла. read(offset, length) — чтение части (из файла на устройстве или из памяти).
  /// Маленькие файлы — одним запросом, большие — частями по 8 МБ с докачкой после обрыва.
  /// path — вложенные папки, создаются при необходимости ("Фото/Камера/2026").
  Future<Node> upload({
    required String? parent,
    required String name,
    required int size,
    required Future<Uint8List> Function(int offset, int length) read,
    String path = '',
    bool rename = true,
    void Function(double)? onProgress,
    String? resumeId,
    bool forceResumable = false,
    Future<void> Function(String)? onSession,
    Future<void> Function()? checkpoint,
  }) async {
    final q = {
      'name': name,
      'parent': ?parent,
      if (path.isNotEmpty) 'path': path,
      if (rename) 'conflict': 'rename',
    };
    await checkpoint?.call();
    if (size <= chunkSize && !forceResumable && resumeId == null) {
      final req = http.Request('POST', url('/api/files/upload', q))
        ..headers.addAll(authHeaders)
        ..bodyBytes = await read(0, size);
      final node = Node.fromJson(
        _decode(await http.Response.fromStream(await _send(req)))
            as Map<String, dynamic>,
      );
      onProgress?.call(1);
      return node;
    }
    final up = resumeId != null
        ? await _json('GET', '/api/uploads/$resumeId') as Map<String, dynamic>
        : await _json(
            'POST',
            '/api/uploads',
            body: {
              'parent': parent ?? '',
              'name': name,
              'size': size,
              'path': path,
              if (rename) 'conflict': 'rename',
            },
          ) as Map<String, dynamic>;
    final id = up['id'] as String;
    await onSession?.call(id);
    var offset = (up['received'] as num?)?.toInt() ?? 0;
    if (offset < 0 || offset > size) {
      throw ApiException(409, 'Некорректное смещение загрузки');
    }
    var retries = 0;
    while (offset < size) {
      await checkpoint?.call();
      final len = (size - offset) < chunkSize ? size - offset : chunkSize;
      final req =
          http.Request('PUT', url('/api/uploads/$id', {'offset': '$offset'}))
            ..headers.addAll(authHeaders)
            ..bodyBytes = await read(offset, len);
      try {
        final d = _decode(
          await http.Response.fromStream(await _send(req)),
        ) as Map<String, dynamic>;
        offset = (d['received'] as num).toInt();
        retries = 0;
        onProgress?.call(offset / size);
      } on ApiException catch (e) {
        // обрыв связи или рассогласование смещения — спрашиваем сервер, сколько он получил, и продолжаем
        if (++retries > 5 ||
            e.status == 401 ||
            e.status == 413 ||
            e.status == 507) {
          rethrow;
        }
        await Future<void>.delayed(Duration(seconds: retries * 2));
        final st =
            await _json('GET', '/api/uploads/$id') as Map<String, dynamic>;
        offset = (st['received'] as num).toInt();
      }
    }
    await checkpoint?.call();
    return Node.fromJson(
      await _json('POST', '/api/uploads/$id/complete') as Map<String, dynamic>,
    );
  }

  Future<void> cancelUpload(String id) async {
    await _json('DELETE', '/api/uploads/$id');
  }

  void close() => _http.close();
}

String formatSize(int b) {
  const u = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'];
  var v = b.toDouble();
  var i = 0;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return i == 0 ? '$b ${u[0]}' : '${v.toStringAsFixed(v < 10 ? 1 : 0)} ${u[i]}';
}
