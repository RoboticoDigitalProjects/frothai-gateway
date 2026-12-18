import subprocess,json,datetime,tempfile,hashlib
from pathlib import Path
root=Path(__file__).parent;results=[]
scanner='aquasec/trivy@sha256:790fd66d1697395d8693d1acaa1ea702406a20f109b6fc7bac8db623eca6c06c'
for label,component in [('gateway','gateway'),('database','postgres')]:
 old='frothai-production-'+component+':20261205';new='frothai-production-'+component+':security-20261207'
 try:
  subprocess.run(['docker','build','--progress','plain','-f',str(root/('Dockerfile.'+component)),'-t',new,str(root)],check=True)
  if component=='gateway':
   a=subprocess.check_output(['docker','run','--rm','--network','none','--entrypoint','sha256sum',old,'/usr/local/bin/frothai-gateway']).decode().split()[0]
   b=subprocess.check_output(['docker','run','--rm','--network','none','--entrypoint','sha256sum',new,'/usr/local/bin/frothai-gateway']).decode().split()[0]
  else:
   a=subprocess.check_output(['docker','run','--rm','--network','none','--entrypoint','postgres',old,'--version']).decode().strip()
   b=subprocess.check_output(['docker','run','--rm','--network','none','--entrypoint','postgres',new,'--version']).decode().strip()
  if a!=b:raise RuntimeError('Application binary or database version unexpectedly changed')
  with tempfile.TemporaryDirectory(prefix='froth-patched-scan-') as d:
   subprocess.run(['docker','image','save',new,'-o',d+'/image.tar'],check=True)
   p=subprocess.run(['docker','run','--rm','--cpus','1','--memory','1g','--cap-drop','ALL','--security-opt','no-new-privileges','-v',d+':/input:ro','-v','froth-production-trivy-cache:/root/.cache',scanner,'image','--input','/input/image.tar','--scanners','vuln','--severity','HIGH,CRITICAL','--format','json','--no-progress'],stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=240)
   if p.returncode:raise RuntimeError('Scanner failed')
   report=json.loads(p.stdout)
   if not report.get('SchemaVersion'):raise RuntimeError('Incomplete scan')
   (root/(label+'-patched-image-scan.json')).write_text(json.dumps(report,indent=2))
   findings=[{'id':v['VulnerabilityID'],'package':v['PkgName'],'severity':v['Severity'],'fixed':v.get('FixedVersion','')} for item in report.get('Results',[]) for v in item.get('Vulnerabilities',[])]
   results.append({'image':new,'binary_or_database_version_unchanged':True,'findings':findings,'passed':not findings})
 except Exception as e:results.append({'image':new,'passed':False,'error':str(e)})
(root/'patched-image-summary.json').write_text(json.dumps({'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'checks':results,'passed':all(x['passed'] for x in results),'deployed':False},indent=2))
print('Patched image preparation finished; running deployment unchanged',flush=True)
