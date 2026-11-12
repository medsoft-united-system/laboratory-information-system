from pathlib import Path
import shutil
import subprocess
import unittest


class ConnectionStatusScript(unittest.TestCase):
    def test_status_uses_get_without_overlapping_or_hidden_tab_polling(self):
        node = shutil.which('node')
        if not node:
            self.skipTest('Node.js is required for JS regression tests')
        script = Path(__file__).resolve().parents[2] / 'lis/web/static/connection.js'
        harness = r'''
const assert=require('node:assert/strict'), vm=require('node:vm'), fs=require('node:fs');
(async()=>{
 const badge={dataset:{},textContent:''},events={},doc={hidden:false,querySelector(){return badge},addEventListener(k,f){events[k]=f}};
 let timer,resolve,fail,calls=0;
 const fetch=(url,options)=>{calls++;assert.equal(url,'/connection/status');assert.ok(!options.method||options.method==='GET');assert.equal(options.cache,'no-store');return new Promise((r,j)=>{resolve=r;fail=j})};
 vm.runInNewContext(fs.readFileSync(process.argv[1],'utf8'),{document:doc,fetch,setInterval(f,ms){assert.equal(ms,15000);timer=f}});
 assert.equal(calls,1);timer();assert.equal(calls,1,'overlapping request');
 resolve({ok:true,json:async()=>({state:'online'})});await new Promise(setImmediate);
 assert.equal(badge.textContent,'Онлайн');assert.equal(badge.dataset.state,'online');
 timer();fail(new Error('offline'));await new Promise(setImmediate);assert.equal(badge.textContent,'Нет связи');
 doc.hidden=true;timer();assert.equal(calls,2);
 doc.hidden=false;events.visibilitychange();assert.equal(calls,3);
 resolve({ok:true,json:async()=>({state:'__proto__'})});await new Promise(setImmediate);assert.equal(badge.textContent,'Нет связи');
 timer();resolve({ok:true,json:async()=>({state:'disconnected'})});await new Promise(setImmediate);assert.equal(badge.textContent,'Отключено');
})().catch(error=>{console.error(error);process.exitCode=1});
'''
        result = subprocess.run([node, '-e', harness, str(script)], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
