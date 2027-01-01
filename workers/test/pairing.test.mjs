import assert from "node:assert/strict";
import { createHmac, createHash, randomBytes } from "node:crypto";

export async function checkDesktop(mf,call,base) {
  const rnd=()=>randomBytes(32).toString("hex");
  const host=rnd(), peer=rnd(), secrets={[host]:rnd(),[peer]:rnd()};
  const keys={}, names={};
  for(const id of [host,peer]){
    const {code}=await call("create_pairing_code");
    keys[id]="ra_device_"+rnd();
    const digest=createHash("sha256").update(keys[id]).digest("hex");
    const login=await fetch(new URL("/v2/pair",base),{method:"POST",headers:{
      Authorization:"Bearer "+code,"X-RA-Device-Key":digest}});
    assert.equal(login.status,200);
    names[id]=(await login.json()).name;
  }
  const bindings={ORACLE_KEY:"k".repeat(64)};
  let code="";
  const post = (op,id,extra={})=>fetch(new URL("/v3/pair/"+op,base),{method:"POST",headers:{
    Authorization:"Bearer "+keys[id],"X-RA-Session":secrets[id],"X-RA-ID":id,"X-RA-Code":code,...extra}});
  assert.equal((await post("new",host,{Authorization:"Bearer ra_device_"+rnd()})).status,401);
  assert.ok((await call("list_devices")).signed_in_devices.includes(names[host]));
  const created=await post("new",host);
  assert.equal(created.status,200);
  code=(await created.json()).code;
  assert.match(code,/^\d{6}$/);
  assert.equal((await post("poll",host)).status,202);
  assert.deepEqual((await (await post("list",peer)).json()).hosts,[{name:names[host],code}]);
  assert.deepEqual(await (await post("claim",peer)).json(),{peer:host});
  assert.equal((await post("claim",peer)).status,409);
  assert.equal((await post("poll",peer)).status,202);
  assert.equal((await post("approve",peer,{"X-RA-Peer":peer})).status,409);
  assert.equal((await post("approve",host,{"X-RA-Peer":rnd()})).status,409);
  assert.equal((await post("poll",host,{"X-RA-Session":rnd()})).status,410);
  const offer=await (await post("poll",host)).json();
  assert.equal(offer.peer,peer);
  assert.equal((await post("approve",host,{"X-RA-Peer":peer})).status,200);
  const grant=await (await post("poll",peer)).json();
  assert.equal(grant.peer,host);
  assert.notEqual(offer.token,grant.token);
  const room=offer.token.split(".")[1];
  assert.equal(grant.secondary,"ra3."+room+"."+createHmac("sha256",bindings.ORACLE_KEY).update("ra3/controller/"+room).digest("hex"));
  const dial=async(role,token,pair=room)=>mf.dispatchFetch("https://example.org/v2/ws",{headers:{
    Upgrade:"websocket","X-RA-Role":role,"X-RA-Pair":pair,Authorization:"Bearer "+token}});
  assert.equal((await dial("controller",offer.token)).status,401);
  assert.equal((await dial("host",offer.token,rnd())).status,401);
  const a=await dial("host",offer.token);
  assert.equal(a.status,101);
  a.webSocket.accept();
  const b=await dial("controller",grant.token);
  assert.equal(b.status,101);
  b.webSocket.accept();
  const rooms=async()=>fetch(new URL("/v3/relay/rooms",base),{method:"POST",headers:{Authorization:"Bearer "+createHmac("sha256",bindings.ORACLE_KEY).update("ra3/rooms").digest("hex")}});
  assert.deepEqual(await (await rooms()).json(),[room]);
  assert.equal((await call("revoke_pairing",{device:names[peer]})).revoked,true);
  assert.equal((await dial("controller",grant.token)).status,403);
  assert.deepEqual(await (await rooms()).json(),[]);
  assert.equal((await post("list",peer)).status,401);
  b.webSocket.close();
  code=(await (await post("new",host)).json()).code;
  assert.equal((await post("cancel",host)).status,200);
  assert.equal((await post("poll",host)).status,410);
  // One login, two role identities. Listing, manual entry and revocation
  // must still require identity separation and explicit approval.
  keys[peer]=keys[host];
  code=(await (await post("new",host)).json()).code;
  assert.equal((await post("claim",peer)).status,200);
  assert.equal((await post("cancel",peer,{"X-RA-Session":rnd()})).status,410);
  assert.equal((await post("cancel",peer)).status,200);
  assert.equal((await post("poll",host)).status,410);
  code=(await (await post("new",host)).json()).code;
  assert.deepEqual((await (await post("list",peer)).json()).hosts,[{name:names[host],code}]);
  assert.equal((await post("claim",host)).status,422);
  assert.equal((await post("claim",peer,{"X-RA-Session":secrets[host]})).status,422);
  assert.equal((await post("claim",peer)).status,200);
  assert.equal((await post("poll",peer)).status,202);
  assert.equal((await post("approve",peer,{"X-RA-Peer":peer})).status,409);
  assert.equal((await post("approve",host,{"X-RA-Peer":peer})).status,200);
  assert.equal((await post("cancel",peer)).status,409);
  const localHost=await (await post("poll",host)).json();
  const localController=await (await post("poll",peer)).json();
  assert.equal(localHost.peer,peer);
  assert.equal(localController.peer,host);
  assert.notEqual(localController.token,localHost.token);
  assert.deepEqual(await (await rooms()).json(),[localHost.token.split(".")[1]]);
  await call("revoke_pairing",{device:names[host]});
  assert.deepEqual(await (await rooms()).json(),[]);
}
