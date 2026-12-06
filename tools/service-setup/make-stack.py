#!/usr/bin/env python3
"""Generate private standalone media configuration. Does not start services or change firewall."""
import argparse
import ipaddress
import json
from pathlib import Path
import re
import secrets

from setup import private_write, save


def make(project, public_ip, turn_host, calls_host, network, output, offset=0):
    ipaddress.IPv4Address(public_ip)
    for value in [turn_host, calls_host or 'unused.example', network]:
        if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]*', value):
            raise ValueError('Неверный домен или имя Docker-сети')
    if project=='messenger' and not calls_host:
        raise ValueError('Messenger: нужен домен calls для WSS')
    if not 0<=offset<=1000:
        raise ValueError('Смещение портов должно быть от 0 до 1000')
    output=Path(output)
    if output.exists() and any(output.iterdir()):
        raise ValueError('Используйте новый пустой каталог: существующие ключи не будут заменены')
    turn_secret=secrets.token_hex(32);turn_port=3478+offset;relay_min=49160+offset;relay_max=49260+offset
    turn_url=f'turn:{turn_host}:{turn_port}'
    media={'networks':{'application':{'external':True,'name':network}},'services':{}}
    common={'restart':'unless-stopped','networks':['application']}
    # coturn's image uses the turnserver user; a Docker config is mounted by the host as root.
    media['services']['turn']={'image':'coturn/coturn:4.6.3','restart':'unless-stopped','network_mode':'host',
        'user':'0:0','command':['-c','/etc/coturn/turnserver.conf'],
        'volumes':['./turnserver.conf:/etc/coturn/turnserver.conf:ro'], 'cap_drop':['ALL'],'security_opt':['no-new-privileges:true']}
    private_write(output/'turnserver.conf',f'''listening-port={turn_port}
listening-ip={public_ip}
relay-ip={public_ip}
realm={turn_host}
fingerprint
use-auth-secret
static-auth-secret={turn_secret}
min-port={relay_min}
max-port={relay_max}
no-tls
no-dtls
no-cli
no-multicast-peers
denied-peer-ip=10.0.0.0-10.255.255.255
denied-peer-ip=172.16.0.0-172.31.255.255
denied-peer-ip=192.168.0.0-192.168.255.255
denied-peer-ip=169.254.0.0-169.254.255.255
user-quota=12
total-quota=300
pidfile=/tmp/turnserver.pid
log-file=stdout
simple-log
''')
    cfg={'version':1,'project':project,'auth':'preserve','turn':{'enabled':True,'urls':[turn_url], 'secret':turn_secret,'stun':f'stun:{turn_host}:{turn_port}'}}
    ports=[f'{turn_port}/TCP+UDP',f'{relay_min}-{relay_max}/UDP']
    if project=='messenger':
        key='API'+secrets.token_hex(12);secret=secrets.token_hex(32)
        tcp=7881+offset;udp=7882+offset
        private_write(output/'livekit.yaml',json.dumps({'port':7880,'rtc':{'tcp_port':tcp,'udp_port':udp,'use_external_ip':True},'keys':{key:secret}},indent=2))
        media['services']['livekit']={**common,'image':'livekit/livekit-server:v1.13.11','command':['--config','/etc/livekit.yaml'],
            'ports':[f'{tcp}:{tcp}/tcp',f'{udp}:{udp}/udp'],'volumes':['./livekit.yaml:/etc/livekit.yaml:ro']}
        cfg['livekit']={'enabled':True,'url':'wss://'+calls_host,'internal_url':'http://livekit:7880','check_url':'https://'+calls_host,'key':key,'secret':secret}
        private_write(output/'Caddy.fragment',calls_host+' {\n    reverse_proxy livekit:7880\n}\n')
        ports.extend([f'{tcp}/TCP',f'{udp}/UDP','443/TCP через ваш Caddy'])
    if project=='socialnet':
        secret=secrets.token_hex(32);port=8189+offset
        config={'logLevel':'info','rtsp':False,'rtmp':False,'hls':False,'srt':False,'webrtc':True,'webrtcAddress':':8889',
                'webrtcLocalUDPAddress':':'+str(port),'webrtcLocalTCPAddress':':'+str(port),'webrtcAdditionalHosts':[public_ip],
                'playback':True,'playbackAddress':':9996','api':False,'authMethod':'internal',
                'authInternalUsers':[{'user':'socialnet','pass':secret,'permissions':[{'action':a,'path':'~^live-[0-9]+$'} for a in ['publish','read','playback']]}],
                'pathDefaults':{'record':True,'recordPath':'/recordings/%path/%Y-%m-%d_%H-%M-%S-%f','recordFormat':'fmp4'},
                'paths':{'~^live-[0-9]+$':{'source':'publisher'}}}
        private_write(output/'mediamtx.yml',json.dumps(config,indent=2))
        media['services']['mediamtx']={**common,'image':'bluenviron/mediamtx:1.21.4','ports':[f'{port}:{port}/udp',f'{port}:{port}/tcp'],
            'volumes':['./mediamtx.yml:/mediamtx.yml:ro','recordings:/recordings']}
        media['volumes']={'recordings':{}}
        cfg['mediamtx']={'enabled':True,'url':'http://mediamtx:8889','playback_url':'http://mediamtx:9996','check_playback_url':'','password':secret}
        ports.append(f'{port}/TCP+UDP')
    private_write(output/'compose.media.json',json.dumps(media,indent=2))
    # Connections are a separate output directory so the wizard can save them without changing server keys.
    save(cfg,output/'connections',{'socialnet':['api','worker'],'messenger':['api'],'cloudbox':['cloudbox']}[project])
    private_write(output/'START.txt','\n'.join([
        'Самостоятельные медиасервисы для '+project,
        'DNS доменов должен указывать на '+public_ip+'. IP должен принадлежать сетевому интерфейсу VPS.',
        'Открыть в firewall только необходимые порты: '+', '.join(ports),
        'Сначала запустите основной Compose приложения, чтобы появилась сеть '+network+'.',
        'Проверьте отсутствие конфликтов портов; на действующем Mango VPS второй стек запускать не нужно.',
        'docker compose -f compose.media.json config --quiet',
        'docker compose -f compose.media.json up -d',
        'Добавьте connections/compose.services.json последним файлом основного Compose приложения.',
        'В нём должны быть реальные имена сервисов приложения; измените их через мастер --services.',
        'Для Messenger: Caddy должен быть подключён к той же внешней Docker-сети; подключите Caddy.fragment и проверьте WSS.',
        'Мастер настройки запускается с --output <этот каталог>/connections.',
        'Внутренние DNS livekit/mediamtx доступны контейнерам в сети приложения; для проверки с хоста задайте отдельный check URL.',
        'TURN/TLS здесь не включён: для сетей, блокирующих UDP и обычный TURN/TCP, нужен отдельный TURNS с сертификатом.',
        'Все файлы с ключами приватные. Не публиковать. Режим входа приложения не изменяется.',
    ])+'\n')


if __name__=='__main__':
    parser=argparse.ArgumentParser(description='Генератор самостоятельного медиастека без экосистемы')
    parser.add_argument('--project',choices=['socialnet','messenger','cloudbox'],required=True)
    parser.add_argument('--public-ip',required=True);parser.add_argument('--turn-host',required=True)
    parser.add_argument('--calls-host',default='');parser.add_argument('--network',required=True)
    parser.add_argument('--output',type=Path,required=True);parser.add_argument('--port-offset',type=int,default=0)
    args=parser.parse_args()
    try:
        make(args.project,args.public_ip,args.turn_host,args.calls_host,args.network,args.output,args.port_offset)
        print('Сформированы приватные конфигурации. Порядок запуска: START.txt. Контейнеры пока не запускались.')
    except ValueError as error:
        parser.error(str(error))
