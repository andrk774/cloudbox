import subprocess,os,json,secrets,time
stage='/opt/mango/staging/audit-cloudbox-20261201'
name='audit-cloudbox-db-'+secrets.token_hex(4);password=secrets.token_urlsafe(32)
try:
 subprocess.run(['docker','run','-d','--rm','--name',name,'--memory','384m','--cpus','1','-e','POSTGRES_USER=tester','-e','POSTGRES_DB=cloudbox_audit','-e','POSTGRES_PASSWORD='+password,'-p','127.0.0.1::5432','postgres:17-alpine'],check=True,stdout=subprocess.DEVNULL)
 info=json.loads(subprocess.check_output(['docker','inspect',name]))[0];port=info['NetworkSettings']['Ports']['5432/tcp'][0]['HostPort']
 for _ in range(30):
  if subprocess.run(['docker','exec',name,'pg_isready','-U','tester'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL).returncode==0:break
  time.sleep(1)
 else:raise RuntimeError('Isolated database unavailable')
 env=os.environ.copy();env['TEST_DATABASE_URL']='postgres://tester:'+password+'@127.0.0.1:'+port+'/cloudbox_audit?sslmode=disable'
 env['CB_TEST_DATABASE_URL']=env['TEST_DATABASE_URL']
 for binary in ['api.test','auth.test']:
  os.chmod(stage+'/'+binary,0o700)
  subprocess.run([stage+'/'+binary,'-test.v','-test.count=1','-test.timeout=180s'],env=env,check=True)
finally:
 subprocess.run(['docker','rm','-f',name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
