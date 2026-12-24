package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestConnectPageConsoleChoice(t *testing.T) {
	html := string(page)
	if !strings.Contains(html, `id="quota" checked`) {
		t.Fatal("console linking should be checked by default")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js unavailable for embedded script test")
	}
	_, script, _ := strings.Cut(html, "<script>")
	script, _, _ = strings.Cut(script, "</script>")
	// Use a local DOM stub; no network requests or real credentials.
	const harness = `
const assert = require('node:assert/strict');
const location = {search:'?state=test', pathname:'/v0/resource/plugins/test/connect'};
const history = {replaceState(){}}, isSecureContext = true;
const fields = {'#quota':{checked:true}, form:{reset(){}, querySelector(){return {}}}};
const document = {querySelector(k){return fields[k] ??= {value:''}}};
let payload;
async function fetch(path, opts){
  if(opts.method === 'POST') payload = JSON.parse(opts.body);
  return {ok:opts.method !== 'POST', json:async()=>({plugins:[{id,effective_enabled:true}]})};
}
`
	const check = `
(async()=>{
  const submit = () => form.onsubmit({preventDefault(){}});
  for(const checked of [true, false, true]){
    if(quota.checked !== checked){quota.checked = checked; quota.onchange()}
    assert.equal(extra.hidden, !checked);
    for(const field of [user, pass]){
      assert.equal(field.required, checked);
      assert.equal(field.disabled, !checked);
      if(!checked) assert.equal(field.value, '');
    }
    if(checked){user.value = 'sample'; pass.value = 'sample'}
    payload = null;
    await submit();
    assert.equal(payload.state, 'test');
    assert.equal(pass.value, '');
    pass.value = 'sample'; // Simulate re-entry before the next toggle.
    if(checked) assert.equal(payload.username, 'sample');
    else assert.deepEqual(Object.keys(payload).sort(), ['key','state']);
  }
})().catch(err=>{console.error(err); process.exitCode=1});
`
	if out, err := exec.Command(node, "-e", harness+script+check).CombinedOutput(); err != nil {
		t.Fatalf("console choice: %v\n%s", err, out)
	}
}
