'use client';
import {useCallback,useEffect,useState} from 'react';
import {ShieldCheck,RefreshCw,AlertTriangle} from 'lucide-react';
type Row=Record<string,any>;
const date=(value?:string)=>value&&!value.startsWith('0001-')?new Intl.DateTimeFormat(undefined,{dateStyle:'long',timeStyle:'short'}).format(new Date(value)):'—';
export function LicenseSettings({api}:any){
 const [data,setData]=useState<Row|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(false);
 const load=useCallback(async()=>{setBusy(true);setError('');try{const out=await api('/api/license');if(!out?.status)throw new Error('License status was not returned');setData(out)}catch(e:any){setError(e.message)}finally{setBusy(false)}},[api]);
 useEffect(()=>{load()},[load]);
 const license=data?.license||{}, valid=data?.status==='valid',development=data?.status==='development';
 const days=valid?Math.max(0,Math.ceil((new Date(license.expires_at).getTime()-new Date(data?.checked_at).getTime())/86400000)):null;
 const warning=valid&&days!==null&&days<=30;
 return <section className="license-card" aria-label="Product license"><div className="license-heading"><div><span className="license-kicker">PRODUCT LICENSE</span><h2><ShieldCheck size={23}/>FrothAI Gateway</h2><p>License ownership, validity and renewal.</p></div><button type="button" disabled={busy} onClick={load}><RefreshCw size={14}/>{busy?'Checking…':'Check license'}</button></div>
 {error?<div className="alert error" role="alert">Unable to check license: {error}</div>:!data?<p role="status">Checking installed license…</p>:<><div className={'license-status '+(development?'development':!valid||warning?'warning':'valid')} role="status">{!valid&&!development||warning?<AlertTriangle size={19}/>:<ShieldCheck size={19}/>}<div><strong>{development?'Development mode':valid?warning?'Renewal due soon':'License active':'License requires attention'}</strong><p>{development?'License enforcement is disabled in this deployment.':valid?`${days} days remaining · New inference requests are licensed.`:data.message}</p></div><span>{data.enforced?'ENFORCEMENT ON':'ENFORCEMENT OFF'}</span></div>
 {!development&&license.license_id&&<dl className="license-details"><div><dt>Licensed to</dt><dd>{license.customer}</dd></div><div><dt>Product</dt><dd>{license.product}</dd></div><div><dt>Valid from</dt><dd>{date(license.not_before)}</dd></div><div><dt>Expires on</dt><dd>{date(license.expires_at)}</dd></div><div><dt>Issued on</dt><dd>{date(license.issued_at)}</dd></div><div><dt>License ID</dt><dd className="license-id">{license.license_id}</dd></div></dl>}
 <div className="license-renewal"><strong>Renew through your license issuer</strong><p>Replace the signed <code>license.json</code> on the deployment host, then select Check license. The trusted public key stays unchanged. Licenses apply to this deployment; they are checked on both AI workers.</p><small>Last checked: {date(data.checked_at)} · Dates shown in your browser’s time zone.</small></div></>}
 </section>
}
