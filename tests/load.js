// k6 run -e FORGE_KEY=... tests/load.js
import http from 'k6/http'
import {check,sleep} from 'k6'
export const options={stages:[{duration:'10s',target:3},{duration:'30s',target:8},{duration:'10s',target:0}]}
export default function(){
 const url=__ENV.FORGE_URL || 'http://127.0.0.1:8080'
 const headers={'Authorization':'Bearer '+__ENV.FORGE_KEY,'Content-Type':'application/json'}
 const body=JSON.stringify({flow:{name:'load',tasks:[{id:'compute',kind:'sum',input:[10,20,30],retries:1}]}})
 const response=http.post(url+'/api/runs',body,{headers})
 check(response,{'accepted':r=>r.status===200 && !!r.json('id')})
 sleep(.25)
}
