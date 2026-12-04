import http from 'node:http'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import path from 'node:path'
// Local synthetic fixture only. No SID calls, credentials or business database.
const fixture = http.createServer((req,res)=>{
 const query=new URL(req.url,'http://127.0.0.1').searchParams.get('search')||''
 const row={user_id:'synthetic',username:'legacy-account',email:'fixture@example.test',employee_no:'TEST-001',xm_name:'XM-A',rj_name:'RJXM-B',real_name:'XM-A',org_unit_id:'raw-unit-A',org_unit_code:'001-A',position_code:'P-01',last_synced_at:'2026-12-04T00:00:00Z'}
 const users= !query || Object.values(row).some(v=>v.includes(query))?[row]:[]
 res.setHeader('Content-Type','application/json');res.end(JSON.stringify({users,total:users.length}))
}).listen(18962,'127.0.0.1')
process.env.VITE_DEV_PROXY_TARGET='http://127.0.0.1:18962'
const vite=await createServer({configFile:false,plugins:[vue()],resolve:{alias:[{find:'@/utils/request',replacement:path.resolve('tests/enterprise-profile/request-fixture.ts')},{find:'@',replacement:path.resolve('src')}]},server:{host:'127.0.0.1',port:18961,strictPort:true,proxy:{'/api':'http://127.0.0.1:18962'}}})
await vite.listen();console.log('Synthetic fixture: http://127.0.0.1:18961/tests/enterprise-profile/index.html')
process.on('SIGINT',async()=>{fixture.close();await vite.close();process.exit()})
