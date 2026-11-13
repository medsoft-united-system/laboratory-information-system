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
 const badge={dataset:{},textContent:''},events={},doc={hidden:false,querySelector(selector){return selector==='[data-connection-state]'?badge:null},addEventListener(k,f){events[k]=f}};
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

    def test_key_is_only_requested_when_needed(self):
        node = shutil.which('node')
        if not node:
            self.skipTest('Node.js is required for JS regression tests')
        script = Path(__file__).resolve().parents[2] / 'lis/web/static/connection.js'
        harness = r'''
const assert=require('node:assert/strict'), vm=require('node:vm'), fs=require('node:fs');
function openForm(hasKey) {
 const identity={value:hasKey?'same':'new'},key={value:'',required:false,disabled:false},field={hidden:false},events={};
 const form={dataset:{hasKey:String(hasKey)},elements:{namedItem(name){return name==='identity'?identity:key}},
   querySelector(){return field},addEventListener(name,fn){events[name]=fn}};
 const document={querySelector(selector){return selector==='[data-connection-form]'?form:null}};
 vm.runInNewContext(fs.readFileSync(process.argv[1],'utf8'),{document});
 return {identity,key,field,change(){events.change()}};
}
const saved=openForm(true);
assert.equal(saved.field.hidden,true,'same clinic should not ask for a saved key');
assert.equal(saved.key.disabled,true,'saved key must not be replaced by a hidden input');
assert.equal(saved.key.required,false);
saved.identity.value='new';saved.change();
assert.equal(saved.field.hidden,false);assert.equal(saved.key.disabled,false);assert.equal(saved.key.required,true);
saved.key.value='key-for-another-clinic';saved.identity.value='same';saved.change();
assert.equal(saved.field.hidden,true);assert.equal(saved.key.value,'','switching back must discard the other clinic key');
assert.equal(saved.key.disabled,true);assert.equal(saved.key.required,false);
saved.identity.value='new';saved.change();assert.equal(saved.key.value,'');
saved.identity.value='replace';saved.change();
assert.equal(saved.field.hidden,false);assert.equal(saved.key.required,true);assert.equal(saved.key.disabled,false);
saved.key.value='replacement';saved.identity.value='same';saved.change();
assert.equal(saved.field.hidden,true);assert.equal(saved.key.value,'');
const first=openForm(false);
assert.equal(first.field.hidden,false);assert.equal(first.key.required,true);assert.equal(first.key.disabled,false);
'''
        result = subprocess.run([node, '-e', harness, str(script)], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
