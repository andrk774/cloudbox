import 'dart:convert';
import 'dart:async';
import 'dart:io';

import 'package:sqflite/sqflite.dart';

/// SQLite transactions coordinate UI controls and independent Workmanager engines.
/// Only the current lease holder may publish progress/session/completion.
class UploadJournal {
  final Database db;
  UploadJournal._(this.db);
  static const leaseDuration = Duration(minutes: 10);

  static Future<UploadJournal> open(File legacy) async {
    await legacy.parent.create(recursive: true);
    final db = await openDatabase(
      '${legacy.path}.db',
      version: 1,
      singleInstance: false,
      onCreate: (db, _) async {
        await db.execute(
          'CREATE TABLE jobs (id TEXT PRIMARY KEY, data TEXT NOT NULL, state TEXT NOT NULL, owner TEXT, expires INTEGER NOT NULL DEFAULT 0, ordinal INTEGER NOT NULL)',
        );
        await db.execute(
          'CREATE TABLE metadata (name TEXT PRIMARY KEY, value TEXT NOT NULL)',
        );
      },
    );
    try {
      // Import the old JSON exactly once; another engine cannot duplicate rows.
      final imported = (await db.query(
        'metadata',
        where: 'name = ?',
        whereArgs: ['imported'],
      )).isNotEmpty;
      final legacyRows = !imported && await legacy.exists()
          ? (jsonDecode(await legacy.readAsString()) as List)
          : const [];
      await _transaction(db, (tx) async {
        if ((await tx.query(
          'metadata',
          where: 'name = ?',
          whereArgs: ['imported'],
        )).isNotEmpty) {
          return;
        }
        var order = 0;
        for (final value in legacyRows) {
          final row = Map<String, dynamic>.from(value);
          if (row['state'] == 'running') row['state'] = 'queued';
          await tx.insert('jobs', {
            'id': row['id'],
            'data': jsonEncode(row),
            'state': row['state'],
            'ordinal': order++,
          }, conflictAlgorithm: ConflictAlgorithm.ignore);
        }
        await tx.insert('metadata', {'name': 'imported', 'value': '1'});
      });
      return UploadJournal._(db);
    } catch (_) {
      await db.close();
      rethrow;
    }
  }

  static Map<String, dynamic> _data(Map<String, Object?> row) =>
      Map<String, dynamic>.from(jsonDecode(row['data'] as String))
        ..['state'] = row['state'];
  Future<List<Map<String, dynamic>>> list() async =>
      (await db.query('jobs', orderBy: 'ordinal')).map(_data).toList();

  Future<void> add(Map<String, dynamic> data) => _transaction(db, (tx) async {
    final ordinal = Sqflite.firstIntValue(
      await tx.rawQuery('SELECT COALESCE(MAX(ordinal), -1) + 1 FROM jobs'),
    )!;
    await tx.insert('jobs', {
      'id': data['id'],
      'data': jsonEncode(data),
      'state': data['state'],
      'ordinal': ordinal,
    });
  });

  Future<void> control(
    String id,
    String state, {
    String detail = '',
    bool? overrideNetwork,
  }) => _transaction(db, (tx) async {
    final rows = await tx.query('jobs', where: 'id = ?', whereArgs: [id]);
    if (rows.isEmpty ||
        ['completed', 'cancelled'].contains(rows.single['state'])) {
      return;
    }
    final row = _data(rows.single)
      ..['state'] = state
      ..['detail'] = detail;
    if (overrideNetwork != null) row['overrideNetwork'] = overrideNetwork;
    // Keep the old lease until checkpoint/release. A quick pause/resume cannot
    // start a second sender while the first request is still in flight.
    await tx.update(
      'jobs',
      {'data': jsonEncode(row), 'state': state},
      where: 'id = ?',
      whereArgs: [id],
    );
  });

  Future<Map<String, dynamic>?> claim(
    String owner, {
    Set<String> except = const {},
  }) => _transaction(db, (tx) async {
    final now = DateTime.now().millisecondsSinceEpoch;
    final excluded = except.isEmpty
        ? ''
        : ' AND id NOT IN (${List.filled(except.length, '?').join(',')})';
    final rows = await tx.query(
      'jobs',
      where:
          "state IN ('queued','waiting','running') AND (owner IS NULL OR expires < ?)$excluded",
      whereArgs: [now, ...except],
      orderBy: 'ordinal',
      limit: 1,
    );
    if (rows.isEmpty) return null;
    final row = _data(rows.single)
      ..['state'] = 'running'
      ..['detail'] = '';
    await tx.update(
      'jobs',
      {
        'data': jsonEncode(row),
        'state': 'running',
        'owner': owner,
        'expires': now + leaseDuration.inMilliseconds,
      },
      where: 'id = ?',
      whereArgs: [row['id']],
    );
    return row;
  });

  Future<bool> checkpoint(
    String id,
    String owner, {
    String? session,
    double? progress,
  }) => _transaction(db, (tx) async {
    final now = DateTime.now().millisecondsSinceEpoch;
    final rows = await tx.query(
      'jobs',
      where: 'id = ? AND owner = ? AND expires >= ?',
      whereArgs: [id, owner, now],
    );
    if (rows.isEmpty) return false;
    final data = _data(rows.single);
    if (session != null) data['session'] = session;
    if (progress != null) data['progress'] = progress;
    await tx.update(
      'jobs',
      {'data': jsonEncode(data), 'expires': now + leaseDuration.inMilliseconds},
      where: 'id = ? AND owner = ?',
      whereArgs: [id, owner],
    );
    return rows.single['state'] == 'running';
  });

  Future<void> release(
    String id,
    String owner,
    String state,
    String detail, {
    double? progress,
  }) => _transaction(db, (tx) async {
    final rows = await tx.query(
      'jobs',
      where: 'id = ? AND owner = ?',
      whereArgs: [id, owner],
    );
    if (rows.isEmpty) return;
    final data = _data(rows.single);
    final current = rows.single['state'];
    // Respect controls written by a different isolate while HTTP was in flight.
    if (current == 'running') {
      data['state'] = state;
      data['detail'] = detail;
      if (progress != null) data['progress'] = progress;
    }
    await tx.update(
      'jobs',
      {
        'data': jsonEncode(data),
        'state': data['state'],
        'owner': null,
        'expires': 0,
      },
      where: 'id = ? AND owner = ?',
      whereArgs: [id, owner],
    );
  });

  Future<bool> get hasPending async => (await db.query(
    'jobs',
    columns: ['id'],
    where: "state IN ('queued','waiting','running')",
    limit: 1,
  )).isNotEmpty;
  Future<void> clear() async => _transaction(db, (tx) async {
    await tx.delete('jobs');
  });
  Future<void> close() => db.close();
}

/// SQLITE_BUSY/LOCKED is transient contention between separate Flutter engines.
/// Release the Dart/SQLite thread before retrying the entire rolled-back transaction.
Future<T> _transaction<T>(
  Database db,
  Future<T> Function(Transaction) action,
) async {
  for (var attempt = 0; ; attempt++) {
    try {
      return await db.transaction(action);
    } on DatabaseException catch (error) {
      final code = error.getResultCode();
      if (attempt >= 19 || code == null || ![5, 6].contains(code & 255)) {
        rethrow;
      }
      await Future<void>.delayed(Duration(milliseconds: 10 * (attempt + 1)));
    }
  }
}
