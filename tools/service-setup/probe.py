"""Bounded protocol checks. No email is sent and no media room is created."""
import base64
import hashlib
import hmac
import json
import os
import smtplib
import socket
import ssl
import struct
import time
import urllib.error
import urllib.parse
import urllib.request


class CheckError(Exception):
    pass


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def http(url, headers=None, data=None, method=None):
    request = urllib.request.Request(url, data=data, headers=headers or {}, method=method)
    # Ignore proxy environment: these are explicit administrator-selected endpoints.
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
    try:
        with client.open(request, timeout=12) as response:
            body = response.read(1024 * 1024 + 1)
            if len(body) > 1024 * 1024:
                raise CheckError('Ответ сервера слишком большой')
            return response.status, body
    except urllib.error.HTTPError as error:
        return error.code, error.read(16384)  # Inspected locally only; never surface provider bodies.


def smtp(config):
    context = ssl.create_default_context()
    connect = smtplib.SMTP_SSL if config['port'] == 465 else smtplib.SMTP
    kwargs = {'timeout': 12}
    if config['port'] == 465:
        kwargs['context'] = context
    with connect(config['host'], config['port'], **kwargs) as client:
        client.ehlo()
        if config['port'] != 465:
            client.starttls(context=context)
            client.ehlo()
        client.login(config['username'], config['password'])
        if client.noop()[0] != 250:
            raise CheckError('SMTP NOOP отклонён')
    return 'TLS, SMTP-авторизация и NOOP проверены. Письмо не отправлялось.'


def b64(data):
    return base64.urlsafe_b64encode(data).rstrip(b'=').decode()


def livekit(config):
    now = int(time.time())
    claims = {'iss': config['key'], 'sub': 'service-setup-check', 'iat': now,
              'nbf': now - 5, 'exp': now + 60, 'video': {'roomList': True}}
    unsigned = b64(b'{"alg":"HS256","typ":"JWT"}') + '.' + b64(json.dumps(claims).encode())
    token = unsigned + '.' + b64(hmac.new(config['secret'].encode(), unsigned.encode(), hashlib.sha256).digest())
    origin = config.get('check_url') or config['url'].replace('wss://', 'https://', 1)
    code, body = http(origin.rstrip('/') + '/twirp/livekit.RoomService/ListRooms',
                      {'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json'}, b'{}')
    if code != 200:
        raise CheckError('LiveKit: HTTP ' + str(code))
    data = json.loads(body)
    if not isinstance(data, dict) or not isinstance(data.get('rooms', []), list):
        raise CheckError('LiveKit вернул неожиданный ответ')
    return 'LiveKit API и ключ проверены. Комнаты не создавались; звонок не проверялся.'


def mediamtx(config):
    # Playback list is read-only and protected with the same credentials as WHIP/WHEP.
    origin = config.get('check_playback_url') or config['playback_url']
    credential = base64.b64encode(('socialnet:' + config['password']).encode()).decode()
    path = origin.rstrip('/') + '/list?path=live-0'
    anonymous, _ = http(path)
    if anonymous != 401:
        raise CheckError('MediaMTX: закрытый playback должен отклонять запрос без пароля (HTTP ' + str(anonymous) + ')')
    code, body = http(path, {'Authorization': 'Basic ' + credential})
    if code == 400:
        # MediaMTX 1.21.x authenticates first, then returns 400 when this recording directory is absent.
        data = json.loads(body)
        error = data.get('error', '') if isinstance(data, dict) else ''
        if re_missing_recording(error):
            return 'MediaMTX проверил пароль; тестовых записей live-0 нет. Публикация эфира не проверялась.'
    if code != 200:
        raise CheckError('MediaMTX playback: HTTP ' + str(code))
    if not isinstance(json.loads(body), list):
        raise CheckError('MediaMTX вернул неожиданный ответ')
    return 'MediaMTX playback и пароль проверены. Публикация и просмотр эфира требуют отдельного теста.'


def re_missing_recording(error):
    return (isinstance(error, str) and error.startswith('lstat ') and error.endswith('/live-0: no such file or directory'))


MAGIC = 0x2112A442


def attribute(kind, value):
    return struct.pack('!HH', kind, len(value)) + value + b'\0' * ((-len(value)) % 4)


def packet(kind, transaction, attributes, key=None):
    body = b''.join(attribute(k, v) for k, v in attributes)
    header = struct.pack('!HHI', kind, len(body) + (24 if key else 0), MAGIC) + transaction
    if key:
        body += attribute(8, hmac.new(key, header + body, hashlib.sha1).digest())
    return header + body


def parse_packet(data, transaction, key=None):
    if len(data) < 20:
        raise CheckError('TURN: неполный ответ')
    kind, size, magic = struct.unpack('!HHI', data[:8])
    if magic != MAGIC or data[8:20] != transaction or len(data) != size + 20:
        raise CheckError('TURN: неверный ответ')
    result, pos, signed = {}, 20, False
    while pos < len(data):
        if pos + 4 > len(data):
            raise CheckError('TURN: неполный атрибут')
        tag, length = struct.unpack('!HH', data[pos:pos + 4])
        if pos + 4 + length > len(data):
            raise CheckError('TURN: повреждённый атрибут')
        value = data[pos + 4:pos + 4 + length]
        if tag == 8 and key:
            header = data[:2] + struct.pack('!H', pos + 24 - 20) + data[4:20]
            signed = hmac.compare_digest(value, hmac.new(key, header + data[20:pos], hashlib.sha1).digest())
            if not signed:
                raise CheckError('TURN: подпись ответа не совпала')
        result[tag] = value
        pos += 4 + length + (-length) % 4
    if key and not signed:
        raise CheckError('TURN: ответ без подписи')
    return kind, result


def receive_exact(sock, length):
    data = b''
    while len(data) < length:
        chunk = sock.recv(length - len(data))
        if not chunk:
            raise CheckError('TURN: соединение закрыто')
        data += chunk
    return data


def turn_endpoint(url):
    scheme, rest = url.split(':', 1)
    parsed = urllib.parse.urlsplit('https://' + rest)
    transport = urllib.parse.parse_qs(parsed.query).get('transport', ['tcp' if scheme == 'turns' else 'udp'])[0]
    return scheme, parsed.hostname, parsed.port or (5349 if scheme == 'turns' else 3478), transport


def turn(config):
    outputs = []
    for url in config['urls']:
        scheme, host, port, transport = turn_endpoint(url)
        kind = socket.SOCK_STREAM if transport == 'tcp' else socket.SOCK_DGRAM
        address = socket.getaddrinfo(host, port, 0, kind)[0]
        with socket.socket(address[0], kind) as raw:
            raw.settimeout(6)
            raw.connect(address[4])
            sock = ssl.create_default_context().wrap_socket(raw, server_hostname=host) if scheme == 'turns' else raw
            try:
                def exchange(method, attributes, key=None):
                    transaction = os.urandom(12)
                    sock.sendall(packet(method, transaction, attributes, key))
                    if kind == socket.SOCK_STREAM:
                        head = receive_exact(sock, 20)
                        body = receive_exact(sock, struct.unpack('!H', head[2:4])[0])
                        response = head + body
                    else:
                        response = sock.recv(65535)
                    return parse_packet(response, transaction, key)
                method, attrs = exchange(3, [(0x19, b'\x11\0\0\0')])
                error = attrs.get(9, b'')
                if method != 0x113 or len(error) < 4 or error[2:4] != b'\x04\x01' or 0x14 not in attrs or 0x15 not in attrs:
                    raise CheckError('TURN не запросил авторизацию; проверьте use-auth-secret')
                username = str(int(time.time()) + 120) + ':service-setup'
                password = base64.b64encode(hmac.new(config['secret'].encode(), username.encode(), hashlib.sha1).digest()).decode()
                realm, nonce = attrs[0x14], attrs[0x15]
                key = hashlib.md5(username.encode() + b':' + realm + b':' + password.encode()).digest()
                auth = [(6, username.encode()), (0x14, realm), (0x15, nonce)]
                method, attrs = exchange(3, [(0x19, b'\x11\0\0\0'), (0x0d, struct.pack('!I', 60))] + auth, key)
                if method != 0x103 or 0x16 not in attrs:
                    raise CheckError('TURN: авторизованное выделение relay отклонено')
                method, _ = exchange(4, [(0x0d, b'\0\0\0\0')] + auth, key)
                if method != 0x104:
                    raise CheckError('TURN: relay выделен, но освобождение не подтверждено (истечёт через 60 секунд)')
                outputs.append(scheme.upper() + '/' + transport.upper())
            finally:
                if sock is not raw:
                    sock.close()
    return ', '.join(outputs) + ': временный relay выделен и освобождён. Двусторонний медиатрафик не проверялся.'


def run(config):
    results = []
    for name, check in [('smtp', smtp), ('turn', turn), ('livekit', livekit), ('mediamtx', mediamtx)]:
        settings = config.get(name)
        if not settings or not settings.get('enabled'):
            continue
        try:
            results.append({'service': name, 'ok': True, 'detail': check(settings)})
        except Exception as error:
            # Exception messages from networking libraries can echo credentials or endpoints.
            message = str(error) if isinstance(error, CheckError) else type(error).__name__
            if isinstance(error, smtplib.SMTPResponseException):
                message = 'SMTP ' + str(error.smtp_code)
            results.append({'service': name, 'ok': False, 'detail': message})
    return results
