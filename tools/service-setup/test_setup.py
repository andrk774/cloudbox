import copy
import hashlib
import json
import importlib.util
import shutil
import subprocess
import secrets
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import probe
import setup


def configured(project='messenger'):
    c=setup.default_config(project)
    c['smtp']={'enabled':True,'host':'postbox.cloud.yandex.net','port':587,'from':'noreply@example.test','username':'test-user','password':"s'ecret$with\\backslash/"}
    c['turn']={'enabled':True,'urls':['turn:turn.example.test:3478'],'secret':'x'*32,'stun':'stun:turn.example.test:3478'}
    if project=='messenger':
        c['livekit']={'enabled':True,'url':'wss://calls.example.test','key':'api-key','secret':'a'*32+'/','internal_url':'http://livekit:7880','check_url':''}
    if project=='socialnet':
        c['mediamtx']={'enabled':True,'url':'http://mediamtx:8889','playback_url':'http://mediamtx:9996','password':'media/password/','check_playback_url':''}
    return c


class SetupTest(unittest.TestCase):
    def test_standalone_media_stacks_match_application_secrets(self):
        spec=importlib.util.spec_from_file_location('media_stack',Path(__file__).with_name('make-stack.py'))
        module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
        for project in setup.PROJECTS:
            with tempfile.TemporaryDirectory() as directory:
                output=Path(directory)/project
                module.make(project,'203.0.113.10','turn.example.test','calls.example.test','test_application',output,30)
                c=json.loads((output/'connections/settings.json').read_text())
                setup.validate(c)
                self.assertIn(c['turn']['secret'],(output/'turnserver.conf').read_text())
                media=json.loads((output/'compose.media.json').read_text())
                self.assertEqual('test_application',media['networks']['application']['name'])
                self.assertFalse(any('id'==name or 'keycloak' in name for name in media['services']))
                if project=='messenger':
                    livekit=json.loads((output/'livekit.yaml').read_text())
                    self.assertEqual(c['livekit']['secret'],livekit['keys'][c['livekit']['key']])
                if project=='socialnet':
                    mediamtx=json.loads((output/'mediamtx.yml').read_text())
                    self.assertEqual(c['mediamtx']['password'],mediamtx['authInternalUsers'][0]['pass'])
                with self.assertRaises(ValueError):module.make(project,'203.0.113.10','turn.example.test','calls.example.test','test_application',output)
                if shutil.which('docker'):
                    subprocess.run(['docker','compose','-f',str(output/'compose.media.json'),'config','--quiet'],check=True,capture_output=True)

    @unittest.skipUnless(shutil.which('docker'),'Docker Compose not installed')
    def test_real_compose_keeps_secret_and_database_environment(self):
        c=configured()
        with tempfile.TemporaryDirectory() as directory:
            output=Path(directory)
            (output/'base.json').write_text(json.dumps({'services':{'api':{'image':'coturn/coturn:4.6.3','environment':{'DATABASE_URL':'keep-me','MANGO_SMTP_PASSWORD':'old'}}}}))
            (output/'overlay.json').write_text(setup.render(c,['api']))
            command=['docker','compose','-p','setup-test-'+secrets.token_hex(6),'-f',str(output/'base.json'),'-f',str(output/'overlay.json')]
            try:
                # config re-escapes dollars for re-serialization. Verify the actual container Env, without starting it.
                subprocess.run(command+['create','--no-build','api'],check=True,capture_output=True)
                cid=subprocess.check_output(command+['ps','--all','-q','api'],text=True).strip()
                data=json.loads(subprocess.check_output(['docker','inspect',cid]))[0]
                env=dict(value.split('=',1) for value in data['Config']['Env'])
                self.assertEqual('keep-me',env['DATABASE_URL'])
                self.assertEqual(c['smtp']['password'],env['MANGO_SMTP_PASSWORD'])
                self.assertFalse(data['State']['Running'])
            finally:
                subprocess.run(command+['down','--remove-orphans'],check=True,capture_output=True)
    def test_all_projects_independent_mapping(self):
        for project in setup.PROJECTS:
            c=configured(project);c['auth']='standalone';env=setup.environment(c)
            self.assertEqual('standalone',env.get('AUTH_MODE',env.get('CB_AUTH_MODE')))
            self.assertFalse(any('ISSUER' in k and v for k,v in env.items()))
            self.assertIn('postbox.cloud.yandex.net',env.values())
        self.assertIn('MANGO_TURN_URLS',setup.environment(configured()))
        self.assertIn('CB_TURN_SECRET',setup.environment(configured('cloudbox')))
        self.assertNotIn('LIVEKIT_URL',setup.environment(configured('cloudbox')))

    def test_preserve_identity_and_secrets(self):
        for project in setup.PROJECTS:
            env=setup.environment(configured(project))
            self.assertFalse(any('AUTH_MODE' in key for key in env))
        c=configured();env=setup.environment(c)
        self.assertEqual(c['livekit']['secret'],env['LIVEKIT_API_SECRET'])
        self.assertEqual(c['smtp']['password'],env['MANGO_SMTP_PASSWORD'])
        c=configured('socialnet')
        self.assertEqual(c['mediamtx']['password'],setup.environment(c)['LIVE_MEDIA_PASSWORD'])

    def test_compose_interpolation_escaped_and_no_global_env_changes(self):
        c=configured();data=json.loads(setup.render(c,['app-backend']))
        self.assertEqual({'app-backend'},set(data['services']))
        self.assertEqual({'environment'},set(data['services']['app-backend']))
        self.assertEqual(c['smtp']['password'].replace('$','$$'),data['services']['app-backend']['environment']['MANGO_SMTP_PASSWORD'])

    def test_secrets_not_returned_and_blank_keeps_existing(self):
        c=configured();redacted=setup.redacted(c)
        self.assertEqual('',redacted['smtp']['password']);self.assertTrue(redacted['smtp']['password_set'])
        form=copy.deepcopy(c);form['smtp']['password']='';form['livekit']['secret']=''
        self.assertEqual(c,setup.merge_form(c,form))

    def test_reject_unsupported_features_and_invalid_endpoints(self):
        c=configured('cloudbox');c['livekit']=configured()['livekit']
        with self.assertRaises(ValueError):setup.validate(c)
        for url in ['http://evil.example', 'https://name:password@example.test', 'https://example.test/path', 'https://example.test/?key=secret']:
            c=configured();c['livekit']['internal_url']=url
            with self.assertRaises(ValueError):setup.validate(c)
        c=configured();c['smtp']['password']='password\nINJECTED=true'
        with self.assertRaises(ValueError):setup.validate(c)
        c=configured();c['turn']['urls']=['turns:turn.example.test:5349?transport=udp']
        with self.assertRaises(ValueError):setup.validate(c)

    def test_private_files_backup_and_secret_exact_roundtrip(self):
        with tempfile.TemporaryDirectory() as directory:
            output=Path(directory)/'private';c=configured();setup.save(c,output,['api'])
            setup.save(c,output,['api'])
            self.assertEqual(c,json.loads((output/'settings.json').read_text(encoding='utf-8')))
            self.assertEqual(1,len(list(output.glob('settings.json.*.bak'))))
            if setup.os.name!='nt':self.assertEqual(0o600,(output/'settings.json').stat().st_mode & 0o777)

    def test_turn_response_signature_and_transaction(self):
        transaction=b'a'*12;key=hashlib.md5(b'test').digest()
        response=probe.packet(0x103,transaction,[(0x16,b'\0\1\0\0\0\0\0\0')],key)
        self.assertEqual(0x103,probe.parse_packet(response,transaction,key)[0])
        for bad in [response[:-1]+b'x',response[:8]+b'z'*12+response[20:],response[:-10]]:
            with self.assertRaises(probe.CheckError):probe.parse_packet(bad,transaction,key)

    def test_errors_do_not_expose_provider_content(self):
        c=configured()
        with patch('probe.smtp',side_effect=RuntimeError('password=secret from provider')):
            result=probe.run({'smtp':c['smtp']})
        self.assertEqual('RuntimeError',result[0]['detail']);self.assertFalse(result[0]['ok'])

    def test_media_probe_requires_auth_and_distinguishes_missing_test_recording(self):
        c=configured('socialnet')['mediamtx']
        with patch('probe.http',side_effect=[(401,b''),(400,b'{"error":"lstat /recordings/live-0: no such file or directory"}')]):
            self.assertIn('пароль',probe.mediamtx(c))
        with patch('probe.http',return_value=(200,b'[]')):
            with self.assertRaises(probe.CheckError):probe.mediamtx(c)
        with patch('probe.http',side_effect=[(401,b''),(400,b'{"error":"unexpected disk failure"}')]):
            with self.assertRaises(probe.CheckError):probe.mediamtx(c)


if __name__=='__main__':unittest.main()
