#!/usr/bin/env python3
"""Portable mail/media setup. Python 3.10+, standard library, no Mango ID dependency."""
import argparse
import copy
import datetime
import getpass
import http.server
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import threading
import urllib.parse

import probe

PROJECTS = {
    'socialnet': {'title': 'SocialNet', 'services': ['api', 'worker'], 'supports': ['smtp', 'turn', 'mediamtx']},
    'messenger': {'title': 'Mango Messenger', 'services': ['api'], 'supports': ['smtp', 'turn', 'livekit']},
    'cloudbox': {'title': 'CloudBox', 'services': ['cloudbox'], 'supports': ['smtp', 'turn']},
}
SCHEMA = {
    'smtp': {'title': 'Почта · Yandex Postbox / SMTP', 'fields': [
        ['host', 'SMTP-сервер', 'text', 'postbox.cloud.yandex.net'], ['port', 'Порт TLS / STARTTLS', 'number', 587],
        ['from', 'Подтверждённый адрес отправителя', 'email', ''], ['username', 'SMTP-логин', 'text', ''],
        ['password', 'SMTP-пароль', 'password', '']]},
    'turn': {'title': 'Звонки · coturn', 'fields': [
        ['urls', 'TURN-адреса через запятую', 'text', ''], ['secret', 'Общий секрет coturn', 'password', ''],
        ['stun', 'STUN-адрес (необязательно)', 'text', '']]},
    'livekit': {'title': 'Групповые звонки · LiveKit', 'fields': [
        ['url', 'Публичный WSS-адрес', 'url', ''], ['internal_url', 'HTTP(S)-адрес из контейнера приложения', 'url', ''],
        ['check_url', 'HTTP(S)-адрес для проверки с этого компьютера (необязательно)', 'url', ''],
        ['key', 'API Key', 'text', ''], ['secret', 'API Secret', 'password', '']]},
    'mediamtx': {'title': 'Эфиры · MediaMTX', 'fields': [
        ['url', 'WHIP/WHEP origin из контейнера SocialNet', 'url', 'http://mediamtx:8889'],
        ['playback_url', 'Playback origin из контейнера SocialNet', 'url', 'http://mediamtx:9996'],
        ['check_playback_url', 'Playback origin для проверки с этого компьютера (необязательно)', 'url', ''],
        ['password', 'Пароль пользователя socialnet в MediaMTX', 'password', '']]},
}


def default_config(project):
    return {'version': 1, 'project': project, 'auth': 'preserve',
            **{key: {'enabled': False, **{k: v for k, _, _, v in SCHEMA[key]['fields']}}
               for key in PROJECTS[project]['supports']}}


def private_write(path, data):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if path.is_symlink() or path.parent.is_symlink():
        raise ValueError('Ссылки вместо файлов настроек не поддерживаются')
    if os.name == 'nt':
        # chmod is not an ACL on Windows. Restrict the dedicated output directory first.
        who = subprocess.check_output(['whoami'], text=True).strip()
        subprocess.run(['icacls', str(path.parent), '/inheritance:r', '/grant:r', who + ':(OI)(CI)F',
                        '*S-1-5-18:(OI)(CI)F'], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    else:
        path.parent.chmod(0o700)
    if path.exists():
        backup = path.with_name(path.name + '.' + datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%S%f') + '.bak')
        fd = os.open(backup, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, 'wb') as out:
            out.write(path.read_bytes())
    temporary = path.with_name('.' + path.name + '.' + secrets.token_hex(6))
    fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(fd, 'w', encoding='utf-8') as out:
            out.write(data)
        os.replace(temporary, path)
    finally:
        if temporary.exists():
            temporary.unlink()


def origin(value, field, schemes=('https', 'http')):
    try:
        parsed = urllib.parse.urlsplit(value)
        parsed.port
        if (parsed.scheme not in schemes or not parsed.hostname or parsed.username is not None
                or parsed.password is not None or parsed.path not in ('', '/') or parsed.query or parsed.fragment):
            raise ValueError()
        if parsed.scheme == 'http':
            try:
                local = ipaddress.ip_address(parsed.hostname).is_private
            except ValueError:
                local = '.' not in parsed.hostname or parsed.hostname.endswith(('.internal', '.local'))
            if not local:
                raise ValueError()
    except ValueError:
        raise ValueError(field + ': нужен origin без пути, логина и параметров; HTTP разрешён только для внутренней сети') from None


def ice_url(value, is_turn=True):
    pattern = r'^(turns?):([A-Za-z0-9.-]+):(\d{1,5})(?:\?transport=(udp|tcp))?$' if is_turn else r'^(stun):([A-Za-z0-9.-]+):(\d{1,5})$'
    match = re.fullmatch(pattern, value)
    if not match or not 1 <= int(match[3]) <= 65535 or (is_turn and match[1] == 'turns' and match[4] == 'udp'):
        raise ValueError('Неверный TURN/STUN-адрес: нужен host:port; TURNS использует TCP')


def validate(config):
    if not isinstance(config, dict) or config.get('version') != 1 or config.get('project') not in PROJECTS:
        raise ValueError('Неизвестный формат или проект')
    if config.get('auth') not in ('preserve', 'standalone'):
        raise ValueError('Неверный режим входа')
    allowed = PROJECTS[config['project']]['supports']
    if set(config) - set(allowed) - {'version', 'project', 'auth'}:
        raise ValueError('Сервис не поддерживается выбранным проектом')
    for name in allowed:
        item = config.get(name)
        if item is None:
            continue
        if not isinstance(item, dict) or type(item.get('enabled')) is not bool:
            raise ValueError('Неверные настройки ' + name)
        fields = {f[0] for f in SCHEMA[name]['fields']}
        if set(item) - fields - {'enabled'}:
            raise ValueError('Неизвестное поле ' + name)
        for key, value in item.items():
            if key == 'enabled':
                continue
            if isinstance(value, str):
                if len(value) > 2048 or any(ord(char) < 32 or ord(char) == 127 for char in value):
                    raise ValueError(name + '.' + key + ': недопустимое значение')
            elif not (key == 'port' and type(value) is int or key == 'urls' and isinstance(value, list)
                      and all(isinstance(x, str) and len(x) <= 512 for x in value)):
                raise ValueError(name + '.' + key + ': неверный тип')
        if not item['enabled']:
            continue
        required = {'smtp': ['host', 'port', 'from', 'username', 'password'], 'turn': ['urls', 'secret'],
                    'livekit': ['url', 'key', 'secret'], 'mediamtx': ['url', 'playback_url', 'password']}[name]
        if any(not item.get(key) for key in required):
            raise ValueError('Заполните обязательные поля: ' + name)
        if name == 'smtp':
            if not re.fullmatch(r'[A-Za-z0-9.-]+', item['host']) or item['port'] not in (465, 587):
                raise ValueError('SMTP: укажите имя сервера и защищённый порт 465 или 587')
            if config['project'] == 'socialnet' and item['port'] != 587:
                raise ValueError('SocialNet: для настройки через окружение используйте 587/STARTTLS; 465/TLS настраивается в админке')
            if not re.fullmatch(r'[^\s<>@]+@[^\s<>@]+\.[^\s<>@]+', item['from']):
                raise ValueError('SMTP: нужен адрес отправителя, подтверждённый у провайдера')
        elif name == 'turn':
            if not isinstance(item['urls'], list) or not 1 <= len(item['urls']) <= (1 if config['project'] == 'socialnet' else 4):
                raise ValueError('TURN: SocialNet поддерживает один адрес, остальные проекты — до четырёх')
            for value in item['urls']:
                ice_url(value)
            if item.get('stun'):
                ice_url(item['stun'], False)
            if len(item['secret']) < 32:
                raise ValueError('TURN: секрет должен содержать не менее 32 символов')
        elif name == 'livekit':
            origin(item['url'], 'LiveKit WSS', ('wss',))
            for key in ['internal_url', 'check_url']:
                if item.get(key):
                    origin(item[key], 'LiveKit ' + key)
            if len(item['secret']) < 32:
                raise ValueError('LiveKit: секрет должен содержать не менее 32 символов')
        else:
            for key in ['url', 'playback_url', 'check_playback_url']:
                if item.get(key):
                    origin(item[key], 'MediaMTX ' + key)
    return config


def environment(config):
    validate(config)
    project, env = config['project'], {}
    if config['auth'] == 'standalone':
        if project == 'cloudbox':
            env.update(CB_AUTH_MODE='standalone', CB_MANGO_ISSUER='', CB_MANGO_CLIENT_ID='', CB_MANGO_CLIENT_SECRET='',
                       CB_OIDC_ISSUER='', CB_OIDC_CLIENT_ID='', CB_OIDC_CLIENT_SECRET='', CB_PASSWORD_LOGIN='true')
        else:
            env.update(AUTH_MODE='standalone', MANGO_ID_ENABLED='false', CUSTOM_OIDC_ENABLED='false')
            if project == 'messenger':
                env.update(ECOSYSTEM_ENABLED='false', SSO_AUTO_LOGIN='false', ACCOUNT_LINKING_ENABLED='false')
    smtp = config.get('smtp')
    if smtp is not None:
        active = smtp['enabled']
        names = {'socialnet': ['SMTP_HOST', 'SMTP_PORT', 'MAIL_FROM', 'SMTP_USER', 'SMTP_PASSWORD'],
                 'messenger': ['MANGO_SMTP_HOST', 'MANGO_SMTP_PORT', 'MANGO_MAIL_FROM', 'MANGO_SMTP_USERNAME', 'MANGO_SMTP_PASSWORD'],
                 'cloudbox': ['CB_SMTP_HOST', 'CB_SMTP_PORT', 'CB_SMTP_FROM', 'CB_SMTP_USER', 'CB_SMTP_PASSWORD']}[project]
        for key, name in zip(['host', 'port', 'from', 'username', 'password'], names):
            env[name] = str(smtp.get(key, '')) if active else ('587' if key == 'port' else '')
        if project == 'messenger':
            env['MANGO_MAIL_ENABLED'] = str(active).lower()
            env['MANGO_SMTP_SECURITY'] = 'TLS' if smtp.get('port') == 465 else 'STARTTLS'
    turn = config.get('turn')
    if turn is not None:
        active = turn['enabled']
        urls = ','.join(turn.get('urls', [])) if active else ''
        keys = {'socialnet': ['CALLS_TURN_URL', 'CALLS_TURN_SECRET', 'CALLS_STUN_URL'],
                'messenger': ['MANGO_TURN_URLS', 'MANGO_TURN_SECRET', None],
                'cloudbox': ['CB_TURN_URLS', 'CB_TURN_SECRET', 'CB_STUN_URLS']}[project]
        env[keys[0]], env[keys[1]] = urls, turn.get('secret', '') if active else ''
        if keys[2]:
            env[keys[2]] = turn.get('stun', '') if active else ''
    livekit = config.get('livekit')
    if livekit is not None:
        for key, name in [('url', 'LIVEKIT_URL'), ('internal_url', 'LIVEKIT_INTERNAL_URL'), ('key', 'LIVEKIT_API_KEY'), ('secret', 'LIVEKIT_API_SECRET')]:
            value = livekit.get(key, '')
            env[name] = (value.rstrip('/') if key in ('url', 'internal_url') else value) if livekit['enabled'] else ''
    media = config.get('mediamtx')
    if media is not None:
        for key, name in [('url', 'LIVE_MEDIA_URL'), ('playback_url', 'LIVE_PLAYBACK_URL'), ('password', 'LIVE_MEDIA_PASSWORD')]:
            value = media.get(key, '')
            env[name] = (value.rstrip('/') if key != 'password' else value) if media['enabled'] else ''
    return env


def render(config, services):
    if not services or any(not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_-]*', service) for service in services):
        raise ValueError('Нужны имена существующих Compose-сервисов приложения')
    # Compose interpolates dollar signs in JSON/YAML values too. Escape them, never shell-evaluate.
    env = {key: value.replace('$', '$$') for key, value in environment(config).items()}
    return json.dumps({'services': {service: {'environment': env} for service in services}}, indent=2, ensure_ascii=False) + '\n'


def redacted(config):
    result = copy.deepcopy(config)
    for name, schema in SCHEMA.items():
        if name not in result:
            continue
        for key, _, kind, _ in schema['fields']:
            if kind == 'password':
                result[name][key + '_set'] = bool(result[name].get(key))
                result[name][key] = ''
    return result


def merge_form(current, form):
    if not isinstance(form, dict) or form.get('project') != current['project']:
        raise ValueError('Неверный проект')
    result = copy.deepcopy(form)
    for name, schema in SCHEMA.items():
        if name not in result:
            continue
        for key, _, kind, _ in schema['fields']:
            if kind == 'password' and result[name].get(key) == '':
                result[name][key] = current.get(name, {}).get(key, '')
    return validate(result)


def save(config, output, services):
    validate(config)
    private_write(output / 'settings.json', json.dumps(config, ensure_ascii=False, indent=2) + '\n')
    private_write(output / 'compose.services.json', render(config, services))


def serve(config, output, services, port):
    if not 1024 <= port <= 65535:
        raise ValueError('Порт мастера: 1024–65535')
    token = secrets.token_urlsafe(32)
    lock = threading.Lock()
    state = {'config': config}
    origin_url = 'http://127.0.0.1:' + str(port)

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def reply(self, code, body, mime='application/json; charset=utf-8'):
            data = body.encode('utf-8') if isinstance(body, str) else json.dumps(body, ensure_ascii=False).encode('utf-8')
            self.send_response(code)
            self.send_header('Content-Type', mime)
            self.send_header('Content-Length', str(len(data)))
            self.send_header('Cache-Control', 'no-store')
            self.send_header('X-Content-Type-Options', 'nosniff')
            self.send_header('Referrer-Policy', 'no-referrer')
            self.send_header('Content-Security-Policy', "default-src 'self'; script-src 'self'; style-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
            self.end_headers()
            self.wfile.write(data)

        def allowed(self):
            return self.headers.get('Host') == '127.0.0.1:' + str(port)

        def do_GET(self):
            if not self.allowed():
                return self.reply(403, {'error': 'Неверный Host'})
            path = urllib.parse.urlsplit(self.path).path
            files = {'/': ('index.html', 'text/html; charset=utf-8'), '/app.js': ('app.js', 'text/javascript; charset=utf-8'), '/style.css': ('style.css', 'text/css; charset=utf-8')}
            if path in files:
                name, mime = files[path]
                return self.reply(200, Path(__file__).with_name(name).read_text(encoding='utf-8'), mime)
            if path == '/api' and secrets.compare_digest(self.headers.get('X-Setup-Token', ''), token):
                return self.reply(200, {'config': redacted(state['config']), 'schema': SCHEMA,
                                        'project': PROJECTS[config['project']], 'services': services, 'output': str(output)})
            self.reply(404, {'error': 'Нет доступа'})

        def do_POST(self):
            if (not self.allowed() or self.headers.get('Origin') != origin_url
                    or not secrets.compare_digest(self.headers.get('X-Setup-Token', ''), token)):
                return self.reply(403, {'error': 'Откройте ссылку мастера из терминала'})
            if self.path not in ('/save', '/check', '/stop'):
                return self.reply(404, {'error': 'Неизвестная операция'})
            if self.headers.get('Content-Type') != 'application/json':
                return self.reply(415, {'error': 'Требуется JSON'})
            if self.path == '/stop':
                self.reply(200, {'message': 'Мастер закрыт'})
                threading.Thread(target=server.shutdown, daemon=True).start()
                return
            try:
                length = int(self.headers.get('Content-Length', '0'))
                if not 0 < length <= 32768:
                    return self.reply(413, {'error': 'Неверный размер запроса'})
                with lock:
                    candidate = merge_form(state['config'], json.loads(self.rfile.read(length)))
                    if self.path == '/save':
                        save(candidate, output, services)
                        state['config'] = candidate
                        return self.reply(200, {'config': redacted(candidate), 'message': 'Настройки и Compose-дополнение сохранены. Примените дополнение при запуске приложения.'})
                    return self.reply(200, {'results': probe.run(candidate)})
            except ValueError as error:
                self.reply(400, {'error': str(error)})
            except Exception:
                self.reply(500, {'error': 'Не удалось выполнить операцию. Проверьте доступ к каталогу настроек.'})

    server = http.server.ThreadingHTTPServer(('127.0.0.1', port), Handler)
    print('Мастер доступен только локально. Для VPS используйте SSH-туннель на этот же порт.', flush=True)
    print(origin_url + '/#' + token, flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()


def main():
    parser = argparse.ArgumentParser(description='Независимая настройка почты и медиасервисов Mango')
    parser.add_argument('command', choices=['serve', 'render', 'check'])
    parser.add_argument('--project', choices=PROJECTS, required=True)
    parser.add_argument('--output', type=Path, required=True, help='Отдельный приватный каталог, не репозиторий')
    parser.add_argument('--services', help='Имена Compose-сервисов через запятую: например socialnet-api,socialnet-worker')
    parser.add_argument('--port', type=int, default=8766)
    args = parser.parse_args()
    os.umask(0o077)
    path = args.output / 'settings.json'
    config = json.loads(path.read_text(encoding='utf-8')) if path.exists() else default_config(args.project)
    if config['project'] != args.project:
        raise ValueError('В этом каталоге настройки другого проекта')
    validate(config)
    services = args.services.split(',') if args.services else PROJECTS[args.project]['services']
    render(config, services)  # Validate service identifiers before starting a server.
    if args.command == 'serve':
        serve(config, args.output, services, args.port)
    elif args.command == 'render':
        save(config, args.output, services)
        print('Сохранён compose.services.json. Секреты не выводятся.')
    else:
        results = probe.run(config)
        print(json.dumps(results, ensure_ascii=False, indent=2))
        if not results:
            print('Нет включённых сервисов для проверки.')
            return 2
        return 0 if all(item['ok'] for item in results) else 1
    return 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, OSError) as error:
        print('Ошибка: ' + (str(error) if isinstance(error, ValueError) else type(error).__name__), file=sys.stderr)
        sys.exit(2)
