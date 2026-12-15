const assert = require('node:assert/strict');
const path = require('node:path');
const tmp = process.argv[2];
const mesh = require(path.join(tmp, 'frphk.node'));
const { approvedPlan } = require(path.join(tmp, 'Policy.js'));

const config = {
  running: true, connected: true, mesh_active: true, mtu: 1180,
  virtual_ip: '100.82.0.2', routes: ['100.82.0.4/32', '100.82.0.3/32']
};
const plan = approvedPlan(config);
assert.equal(plan.approval(), '100.82.0.2|1180|100.82.0.3,100.82.0.4');
assert.equal(plan.approval(), approvedPlan({...config, routes: [...config.routes].reverse()}).approval());
assert.notEqual(plan.approval(), approvedPlan({...config, routes: ['10.1.2.3/32']}).approval());
for (const route of ['0.0.0.0/0','10.1.0.0/24','127.0.0.1/32','192.0.2.1/32',
                     '100.82.0.2/32','10.1.2.3/032','10.0.0.257/32','10.1.2.03/32','::/0']) {
  assert.throws(() => approvedPlan({...config, routes: [route]}));
}
for (const bad of [{routes: []}, {mtu: 1501}, {mtu: 575}, {connected: false},
                   {mesh_active: false}, {routes: ['10.0.0.1/32','10.0.0.1/32']}]) {
  assert.throws(() => approvedPlan({...config, ...bad}));
}

async function run() {
  assert.equal(mesh.alive(), false);
  assert.equal(mesh.start(tmp), false); // real C ABI, no identity yet
  assert.equal(mesh.attach(-1), false);
  assert.equal(await mesh.enroll(tmp, '127.0.0.1:1', 'unused', 'not-a-pin', 'test'), false);
  assert.equal(await mesh.enroll(tmp, '127.0.0.1:1', '', 'not-a-pin', 'test'), false);
  assert.deepEqual(JSON.parse(mesh.status()), {});
  mesh.stop();
  mesh.stop();
  console.log('Node-API, Go C ABI and /32 policy checks passed');
}
run().catch((err) => { console.error(err); process.exitCode = 1; });
