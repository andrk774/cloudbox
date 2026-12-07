import 'dart:convert';
import 'dart:math';

import 'package:crypto/crypto.dart';
import 'package:flutter_web_auth_2/flutter_web_auth_2.dart';
import 'package:http/http.dart' as http;

import 'api.dart';
import 'storage.dart';

class MangoLogin {
  static const scheme = 'ru.mangoecosystem.cloudbox';
  static String _random() => base64Url
      .encode(List.generate(32, (_) => Random.secure().nextInt(256)))
      .replaceAll('=', '');

  static Future<Account> signIn(String server) async {
    final base = CloudBoxApi.normalizeServer(server);
    if (base.scheme != 'https') {
      throw ApiException(400, 'Для входа с Mango ID нужен адрес HTTPS.');
    }
    final verifier = _random(), state = _random();
    final challenge = base64Url
        .encode(sha256.convert(utf8.encode(verifier)).bytes)
        .replaceAll('=', '');
    final start = base
        .resolve('/api/auth/oidc/mango/start')
        .replace(
          queryParameters: {
            'mobile_challenge': challenge,
            'mobile_state': state,
          },
        );
    final result = Uri.parse(
      await FlutterWebAuth2.authenticate(
        url: start.toString(),
        callbackUrlScheme: scheme,
      ),
    );
    if (result.scheme != scheme ||
        result.host != 'login' ||
        result.queryParameters['state'] != state ||
        result.queryParameters['code'] == null) {
      throw ApiException(
        401,
        'Не удалось подтвердить ответ Mango ID. Повторите вход.',
      );
    }
    final client = http.Client();
    try {
      final response = await client
          .post(
            base.resolve('/api/auth/mobile/exchange'),
            headers: {'Content-Type': 'application/json'},
            body: jsonEncode({
              'code': result.queryParameters['code'],
              'verifier': verifier,
            }),
          )
          .timeout(const Duration(seconds: 20));
      if (response.statusCode != 200) {
        throw ApiException(
          response.statusCode,
          'Вход истёк или сервер не поддерживает вход из приложения. Повторите вход.',
        );
      }
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      final token = data['access_token'];
      if (token is! String || token.isEmpty || data['username'] is! String) {
        throw ApiException(502, 'Некорректный ответ сервера.');
      }
      return Account(
        base.toString(),
        data['username'] as String,
        '@bearer:$token',
      );
    } finally {
      client.close();
    }
  }
}
