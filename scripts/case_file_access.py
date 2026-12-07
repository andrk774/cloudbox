"""Reproduce file sharing/revocation on an isolated Linux instance (Docker required).

python3 scripts/case_file_access.py --binary ./cloudbox --evidence ./case-result.json
Only a new disposable PostgreSQL container and a temporary data directory are used.
No existing CloudBox URL, credentials or database configuration are accepted.
"""
import argparse
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
from datetime import datetime, timezone
import urllib.error
import urllib.request


class Client:
    def __init__(self, base):
        self.base = base
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def request(self, method, path, body=None, raw=None, headers=None):
        h = dict(headers or {})
        if body is not None:
            raw = json.dumps(body).encode()
            h['Content-Type'] = 'application/json'
        request = urllib.request.Request(self.base + path, data=raw, method=method, headers=h)
        try:
            response = self.opener.open(request, timeout=15)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            return response.code, response.read(), dict(response.headers)


def run(binary, evidence):
    result = {'case': 'CloudBox: grant read access, download, revoke',
              'started_at_utc': datetime.now(timezone.utc).isoformat(),
              'binary_sha256': hashlib.sha256(binary.read_bytes()).hexdigest(),
              'checks': [], 'passed': False, 'cleanup': {}}
    name = 'cloudbox-case-' + secrets.token_hex(6)
    server = None
    created = False

    def command(args, **kwargs):
        return subprocess.run(args, check=True, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE, timeout=90, **kwargs)

    def check(label, condition, **details):
        result['checks'].append({'step': label, 'passed': bool(condition), **details})
        print(('PASS ' if condition else 'FAIL ') + label, flush=True)
        if not condition:
            raise AssertionError(label)

    def request(client, label, method, path, expected, **kwargs):
        status, data, headers = client.request(method, path, **kwargs)
        check(label, status == expected, expected_status=expected, actual_status=status)
        return data, headers

    def stop():
        nonlocal server
        if server is not None:
            server.terminate()
            try:
                server.wait(timeout=10)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=10)
            server = None

    try:
        password = secrets.token_urlsafe(32)
        command(['docker', 'run', '-d', '--rm', '--pull=never', '--name', name,
                 '--memory', '384m', '--cpus', '1', '-e', 'POSTGRES_USER=caseuser',
                 '-e', 'POSTGRES_DB=cloudbox_case', '-e', 'POSTGRES_PASSWORD=' + password,
                 '-p', '127.0.0.1::5432', 'postgres:17-alpine'])
        created = True
        info = json.loads(command(['docker', 'inspect', name]).stdout)[0]
        result['postgres_image_id'] = info['Image']
        port = info['NetworkSettings']['Ports']['5432/tcp'][0]['HostPort']
        for _ in range(40):
            ready = subprocess.run(['docker', 'exec', name, 'pg_isready', '-U', 'caseuser'],
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5)
            if ready.returncode == 0:
                break
            time.sleep(.5)
        else:
            raise RuntimeError('Disposable database did not start')

        with tempfile.TemporaryDirectory(prefix='cloudbox-case-') as temporary:
            try:
                with socket.socket() as sock:
                    sock.bind(('127.0.0.1', 0))
                    http_port = sock.getsockname()[1]
                base = 'http://127.0.0.1:' + str(http_port)
                # Deliberately do not inherit production CB_*, SMTP, FCM or OIDC settings.
                env = {'PATH': os.environ['PATH'], 'HOME': temporary,
                       'CB_DATABASE_URL': f'postgres://caseuser:{password}@127.0.0.1:{port}/cloudbox_case?sslmode=disable',
                       'CB_LISTEN': f'127.0.0.1:{http_port}', 'CB_PUBLIC_URL': base,
                       'CB_DATA_DIR': temporary + '/blobs', 'CB_TMP_DIR': temporary + '/tmp',
                       'CB_SECRET': secrets.token_hex(32), 'CB_ALLOW_REGISTRATION': 'false',
                       'CB_DEFAULT_QUOTA_MB': '10', 'CB_MAX_UPLOAD_MB': '5',
                       'CB_AUTH_MODE': 'standalone', 'CB_SFU': 'false'}
                identities = {}
                for username in ('case_owner', 'case_reader', 'case_outsider'):
                    user_password = secrets.token_urlsafe(24)
                    command([str(binary), 'useradd', username, user_password], env=env)
                    identities[username] = user_password

                with open(Path(temporary) / 'server.log', 'ab') as logs:
                    def start():
                        nonlocal server
                        server = subprocess.Popen([str(binary)], env=env, stdout=logs, stderr=logs)
                        for _ in range(60):
                            try:
                                with urllib.request.urlopen(base + '/api/auth/providers', timeout=1):
                                    return
                            except (OSError, urllib.error.URLError):
                                if server.poll() is not None:
                                    raise RuntimeError('Isolated CloudBox process exited')
                                time.sleep(.2)
                        raise RuntimeError('Isolated CloudBox did not become ready')

                    start()
                    owner, reader, outsider, anonymous = (Client(base) for _ in range(4))
                    ids = {}
                    for client, username in zip((owner, reader, outsider), identities):
                        data, _ = request(client, 'login ' + username, 'POST', '/api/auth/login', 200,
                                          body={'username': username, 'password': identities[username]})
                        ids[username] = json.loads(data)['user']['id']
                    content = b'CloudBox reproducible access case.\nOwner shares this file read-only.\n'
                    data, _ = request(owner, 'owner uploads file', 'POST',
                                      '/api/files/upload?name=access-case.txt', 201, raw=content)
                    node = json.loads(data)['id']
                    file_path = '/api/files/' + node
                    content_path = file_path + '/content'
                    result['content_sha256'] = hashlib.sha256(content).hexdigest()
                    request(anonymous, 'anonymous cannot download', 'GET', content_path, 401)
                    request(reader, 'reader cannot download before grant', 'GET', content_path, 404)
                    request(reader, 'reader cannot view metadata before grant', 'GET', file_path, 404)
                    data, _ = request(owner, 'owner grants read-only access', 'POST', '/api/user-shares', 201,
                                      body={'node_id': node, 'user_id': ids['case_reader'], 'can_write': False})
                    share_path = '/api/user-shares/' + json.loads(data)['id']
                    data, _ = request(reader, 'reader lists shared files', 'GET', '/api/shared-with-me', 200)
                    check('file appears in shared-with-me', any(item['id'] == node for item in json.loads(data)))
                    data, headers = request(reader, 'reader downloads after grant', 'GET', content_path, 200)
                    check('download matches original bytes', data == content)
                    etag = headers.get('ETag', headers.get('Etag', ''))
                    check('download has version ETag', bool(etag))
                    request(reader, 'read-only recipient cannot overwrite', 'PUT', content_path, 403, raw=b'changed')
                    request(reader, 'recipient cannot elevate own rights', 'PATCH', share_path, 403,
                            body={'can_write': True})
                    request(outsider, 'unrelated user remains denied', 'GET', content_path, 404)
                    stop()
                    start()
                    data, _ = request(reader, 'same session downloads after server restart', 'GET', content_path, 200)
                    check('bytes survive server restart', data == content)
                    request(owner, 'owner revokes access', 'DELETE', share_path, 200)
                    request(reader, 'same session is still authenticated', 'GET', '/api/me', 200)
                    for label, path, headers in (
                            ('old download URL denied after revoke', content_path, {}),
                            ('metadata denied after revoke', file_path, {}),
                            ('range download denied after revoke', content_path, {'Range': 'bytes=0-9'}),
                            ('conditional download denied after revoke', content_path, {'If-None-Match': etag}),
                            ('explicit version denied after revoke', content_path + '?version=' + etag.strip('"'), {})):
                        data, _ = request(reader, label, 'GET', path, 404, headers=headers)
                        check(label + ': no file bytes', content not in data)
                    data, _ = request(reader, 'shared list remains readable', 'GET', '/api/shared-with-me', 200)
                    check('revoked file disappears from shared list', all(item['id'] != node for item in json.loads(data)))
                    data, _ = request(owner, 'owner retains download access', 'GET', content_path, 200)
                    check('owner file unchanged', data == content)
                    result['passed'] = True
            finally:
                stop()
        result['cleanup']['temporary_files_removed'] = not Path(temporary).exists()
    except Exception as error:
        # Never include subprocess argv: temporary passwords are command arguments.
        result['error'] = str(error) if isinstance(error, (AssertionError, RuntimeError)) else type(error).__name__
        print('FAILED: ' + result['error'], flush=True)
    finally:
        stop()
        if created:
            removed = subprocess.run(['docker', 'rm', '-f', name], stdout=subprocess.DEVNULL,
                                     stderr=subprocess.DEVNULL, timeout=30)
            result['cleanup']['database_container_removed'] = removed.returncode == 0
            if removed.returncode:
                result['passed'] = False
        result['finished_at_utc'] = datetime.now(timezone.utc).isoformat()
        evidence.parent.mkdir(parents=True, exist_ok=True)
        evidence.write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    return 0 if result['passed'] else 1


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--evidence', type=Path, required=True)
    options = parser.parse_args()
    if os.name != 'posix':
        parser.error('Run on Linux with Docker and the Linux CloudBox binary')
    raise SystemExit(run(options.binary.resolve(strict=True), options.evidence.resolve()))
