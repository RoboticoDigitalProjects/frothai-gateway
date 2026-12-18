import subprocess,tempfile,json,datetime
from pathlib import Path
root=Path(__file__).parent
scanner='aquasec/trivy@sha256:790fd66d1697395d8693d1acaa1ea702406a20f109b6fc7bac8db623eca6c06c'
results=[]
for label,image in [('gateway','frothai-production-gateway:20261205'),('database','frothai-production-postgres:20261205')]:
 try:
  with tempfile.TemporaryDirectory(prefix='froth-image-scan-') as d:
   subprocess.run(['docker','image','save',image,'-o',d+'/image.tar'],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.PIPE)
   p=subprocess.run(['docker','run','--rm','--cpus','1','--memory','1g','--cap-drop','ALL','--security-opt','no-new-privileges','-v',d+':/input:ro','-v','froth-production-trivy-cache:/root/.cache',scanner,'image','--input','/input/image.tar','--scanners','vuln','--severity','HIGH,CRITICAL','--format','json','--no-progress'],stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=240)
   if p.returncode:raise RuntimeError('Scanner exit '+str(p.returncode))
   report=json.loads(p.stdout)
   if not report.get('SchemaVersion') or not report.get('ArtifactName'):raise RuntimeError('Incomplete report')
   (root/(label+'-image-scan.json')).write_text(json.dumps(report,indent=2))
   findings=[{'id':v['VulnerabilityID'],'package':v['PkgName'],'severity':v['Severity'],'fixed':v.get('FixedVersion','')} for item in report.get('Results',[]) for v in item.get('Vulnerabilities',[])]
   results.append({'image':label,'complete':True,'findings':findings,'passed':not findings})
 except Exception as e:results.append({'image':label,'complete':False,'passed':False,'error':str(e)})
(root/'image-scan-summary.json').write_text(json.dumps({'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'checks':results,'passed':all(v['passed'] for v in results)},indent=2))
print('Image scan completed',flush=True)
