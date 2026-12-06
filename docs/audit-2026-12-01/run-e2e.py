import subprocess,os,json,secrets,time,tempfile,socket,urllib.request
stage='/opt/mango/staging/audit-cloudbox-20261201'
name='audit-cloudbox-e2e-'+secrets.token_hex(4);password=secrets.token_urlsafe(32);server=None
try:
 subprocess.run(['docker','run','-d','--rm','--name',name,'--memory','384m','--cpus','1','-e','POSTGRES_USER=tester','-e','POSTGRES_DB=cloudbox_audit','-e','POSTGRES_PASSWORD='+password,'-p','127.0.0.1::5432','postgres:17-alpine'],check=True,stdout=subprocess.DEVNULL)
 info=json.loads(subprocess.check_output(['docker','inspect',name]))[0];port=info['NetworkSettings']['Ports']['5432/tcp'][0]['HostPort']
 for _ in range(30):
  if subprocess.run(['docker','exec',name,'pg_isready','-U','tester'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL).returncode==0:break
  time.sleep(1)
 else:raise RuntimeError('Isolated database unavailable')
 with tempfile.TemporaryDirectory(prefix='audit-cloudbox-data-') as data:
  with socket.socket() as sock:sock.bind(('127.0.0.1',0));httpport=sock.getsockname()[1]
  base='http://127.0.0.1:'+str(httpport)
  env={'PATH':os.environ['PATH'],'HOME':data,'CB_DATABASE_URL':'postgres://tester:'+password+'@127.0.0.1:'+port+'/cloudbox_audit?sslmode=disable','CB_LISTEN':'127.0.0.1:'+str(httpport),'CB_PUBLIC_URL':base,'CB_URL':base,'CB_DATA_DIR':data+'/blobs','CB_TMP_DIR':data+'/tmp','CB_SECRET':secrets.token_hex(32),'CB_MAX_VERSIONS':'2','CB_DEFAULT_QUOTA_MB':'50','CB_MAX_UPLOAD_MB':'20','CB_ALLOW_REGISTRATION':'false','CB_AUTH_MODE':'standalone'}
  os.mkdir(data+'/tmp');os.chmod(stage+'/cloudbox',0o700)
  subprocess.run([stage+'/cloudbox','useradd','-admin','andrey','secret123'],env=env,check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
  with open(data+'/server.log','wb') as logs:
   server=subprocess.Popen([stage+'/cloudbox'],env=env,stdout=logs,stderr=logs)
   for _ in range(40):
    try:
     urllib.request.urlopen(base+'/api/auth/providers',timeout=2);break
    except Exception:
     if server.poll() is not None:raise RuntimeError('Isolated server exited')
     time.sleep(.25)
   subprocess.run(['python3',stage+'/e2e.py'],env=env,check=True,timeout=180)
finally:
 if server:
  server.terminate()
  try:server.wait(timeout=10)
  except subprocess.TimeoutExpired:server.kill();server.wait()
 subprocess.run(['docker','rm','-f',name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
