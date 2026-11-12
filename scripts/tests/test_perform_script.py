"""Exercise the shipped JS with DOM events, including Unicode boundaries."""
from pathlib import Path
import shutil
import subprocess
import unittest


class PerformClientValidation(unittest.TestCase):
    def test_invalid_values_keep_text_and_do_not_disable_submission(self):
        node = shutil.which('node')
        if not node:
            self.skipTest('Node.js is required for the shipped JS regression test')
        script = Path(__file__).resolve().parents[2] / 'lis/web/static/perform.js'
        harness = r'''
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
function mount(value) {
  const handlers = {}, inputHandlers = {};
  const field = {value, error:'', setCustomValidity(v){this.error=v}, setAttribute(k,v){this[k]=v}, reportValidity(){this.reported=true}, addEventListener(e,f){inputHandlers[e]=f}};
  const button = {disabled:false, textContent:'Зафиксировать результат'};
  const error = {textContent:''}, count = {textContent:''};
  const form = {querySelector(s){if(s.startsWith('textarea')) return field; if(s.startsWith('button'))return button; if(s.includes('error'))return error; return count;}, addEventListener(e,f){handlers[e]=f}};
  vm.runInNewContext(fs.readFileSync(process.argv[1],'utf8'),{document:{querySelectorAll(){return [form]}}});
  return {field,button,error,count,inputHandlers,submit(){const event={preventDefault(){this.prevented=true}};handlers.submit(event);return event}};
}
for (const value of [' ', 'Я'.repeat(2001), '🧪'.repeat(2001), String.fromCodePoint(0), 'Я'.repeat(1998)+String.fromCodePoint(10)+'x']) {
 const view=mount(value), event=view.submit();
 assert.equal(event.prevented,true,'invalid value submitted');
 assert.equal(view.button.disabled,false,'invalid input disabled correction');
 assert.equal(view.field.value,value,'text was changed');
 assert.ok(view.error.textContent.length>0,'missing field error');assert.equal(view.field['aria-invalid'],'true');
 view.field.value='Отрицательно';view.inputHandlers.input();
 assert.equal(view.error.textContent,'');assert.equal(view.field.error,'');assert.equal(view.field['aria-invalid'],'false');
 assert.notEqual(view.submit().prevented,true);assert.equal(view.button.disabled,true);
}
for (const value of ['Я'.repeat(2000),'🧪'.repeat(2000),String.fromCodePoint(0x85)+'Я'.repeat(2000)+String.fromCodePoint(0x85), 'Я'.repeat(1997)+String.fromCodePoint(10)+'x']) {
 const view=mount(value);assert.notEqual(view.submit().prevented,true);assert.equal(view.button.disabled,true);
}
// FEFF is not Unicode White_Space and must count as a rune, as in Go.
assert.equal(mount(String.fromCodePoint(0xfeff)+'Я'.repeat(2000)).submit().prevented,true);
'''
        result = subprocess.run([node, '-e', harness, str(script)], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
