// A short code introduces two public fingerprints. Only local confirmation
// on the host grants access. Relay tickets never grant access to a device.
const enc = new TextEncoder();
const hex = (b: ArrayBuffer) => Array.from(new Uint8Array(b), n => n.toString(16).padStart(2, "0")).join("");
const digest = async (s: string) => hex(await crypto.subtle.digest("SHA-256", enc.encode(s)));
const id = /^[0-9a-f]{64}$/;
const lifetime = 180000;

export interface Keys {
  PAIRS: DurableObjectNamespace;
  HOST_TOKEN: string;
  ACCESS_TOKEN: string;
  ORACLE_KEY?: string;
  ORACLE_URL?: string;
}
export async function ticket(key: string, role: string, room: string): Promise<string> {
  const hmac = await crypto.subtle.importKey("raw", enc.encode(key), {name:"HMAC", hash:"SHA-256"}, false, ["sign"]);
  const signature = await crypto.subtle.sign("HMAC", hmac, enc.encode("ra3/"+role+"/"+room));
  return "ra3." + room + "." + hex(signature);
}

function reply(status: number, body: object = {}) {
  return Response.json(body, {status, headers:{"Cache-Control":"no-store"}});
}
type Row = {
  code: string; host: string; owner: string; peer: string; guest: string;
  hostName:string; guestName:string; room: string; expires: number; approved: number; address: string;
};

// Earlier preview versions kept unauthenticated pending codes in this object.
// Keep the export for existing deployments, but never redeem that state.
export class PairDesk {
  constructor(private state: DurableObjectState) {}
  async alarm() { await this.state.storage.deleteAll(); }
  fetch() { return reply(410); }
}

export async function roomProof(key:string) {
  const hmac=await crypto.subtle.importKey("raw",enc.encode(key),{name:"HMAC",hash:"SHA-256"},false,["sign"]);
  return hex(await crypto.subtle.sign("HMAC",hmac,enc.encode("ra3/rooms")));
}

export class DesktopRegistry {
  private sql: SqlStorage;
  constructor(private state: DurableObjectState, private env: Keys) {
    this.sql = state.storage.sql;
    this.sql.exec("CREATE TABLE IF NOT EXISTS pending(code TEXT PRIMARY KEY, host TEXT, owner TEXT, peer TEXT, guest TEXT, room TEXT, expires INTEGER, approved INTEGER, address TEXT, hostName TEXT, guestName TEXT)");
    this.sql.exec("CREATE TABLE IF NOT EXISTS rooms(room TEXT PRIMARY KEY, host TEXT UNIQUE, controller TEXT)");
    this.sql.exec("CREATE TABLE IF NOT EXISTS limits(bucket TEXT PRIMARY KEY, until_ms INTEGER, hits INTEGER)");
  }
  private clean(now: number) {
    this.sql.exec("DELETE FROM pending WHERE expires <= ?", now);
    this.sql.exec("DELETE FROM limits WHERE until_ms <= ?", now);
  }
  async alarm() {
    this.clean(Date.now());
    if (this.sql.exec("SELECT 1 FROM pending UNION ALL SELECT 1 FROM limits LIMIT 1").toArray().length)
      await this.state.storage.setAlarm(Date.now()+60000);
  }
  private limited(bucket: string, max: number, now: number) {
    const {hits} = this.sql.exec<{hits:number}>(
      "INSERT INTO limits VALUES (?, ?, 1) ON CONFLICT(bucket) DO UPDATE SET hits=hits+1 RETURNING hits",
      bucket, now+60000).one();
    return hits > max;
  }
  private close(room:string) {
    this.sql.exec("DELETE FROM rooms WHERE room=?",room);
    this.state.waitUntil(this.env.PAIRS.getByName("v3:"+room).fetch("https://pair.invalid/revoke",{method:"POST"}));
  }
  revoke(name:string) {
    this.sql.exec("DELETE FROM pending WHERE hostName=? OR guestName=?",name,name);
    for(const {room} of [...this.sql.exec<{room:string}>("SELECT room FROM rooms WHERE host=? OR controller=?",name,name)])
      this.close(room);
  }
  rooms() {
    return [...this.sql.exec<{room:string}>("SELECT room FROM rooms")].map(r=>r.room);
  }
  async fetch(req: Request): Promise<Response> {
    const h = req.headers, op = new URL(req.url).pathname.slice(9);
    const fp = h.get("X-RA-ID") ?? "", code = h.get("X-RA-Code") ?? "";
    const proof = h.get("X-RA-Session") ?? "";
    if (!id.test(proof) || !id.test(fp) ||
        (!["new","list","status"].includes(op) && !/^[0-9]{6}$/.test(code))) return reply(400);
    const hash = await digest(proof);
    const ip = await digest(h.get("CF-Connecting-IP") ?? "local");
    if (await this.state.storage.getAlarm() === null)
      await this.state.storage.setAlarm(Date.now()+60000);
    // All reads, claims and transitions below run synchronously in one object.
    const [owner] = this.sql.exec<{name:string}>("SELECT name FROM device_keys WHERE digest=?", h.get("X-RA-Device-Key") ?? "");
    if (!owner) return reply(401);
    const name = owner.name;
    const now = Date.now();
    this.clean(now);
    if (this.limited("all", 6000, now) ||
        this.limited(ip+":"+op, op==="new" || op==="claim" ? 10 : 300, now)) return reply(429);
    if (op === "status") return reply(200,{name});
    if (op === "list") {
      const hosts=[...this.sql.exec<{name:string;code:string}>("SELECT hostName AS name,code FROM pending WHERE peer='' ORDER BY expires DESC")];
      return reply(200,{hosts});
    }
    if (op === "new") {
      this.sql.exec("DELETE FROM pending WHERE hostName=? AND approved=0",name);
      if (this.limited("create", 200, now)) return reply(429);
      const room = hex(crypto.getRandomValues(new Uint8Array(32)).buffer);
      for (let i=0; i<8; ++i) {
        const n = crypto.getRandomValues(new Uint32Array(1))[0];
        if (n >= 4294000000) continue;
        const short = String(n % 1000000).padStart(6, "0");
        if (this.sql.exec("INSERT OR IGNORE INTO pending VALUES (?,?,?,'','',?,?,0,'',?,'')",
          short, fp, hash, room, now+lifetime, name).rowsWritten) return reply(200,{code:short});
      }
      return reply(503);
    }
    if (op === "claim" && this.limited("claim", 300, now)) return reply(429);
    const row = this.sql.exec<Row>("SELECT * FROM pending WHERE code=?", code).toArray()[0];
    if (!row) return reply(410);
    if (op === "claim") {
      // Two windows on one installation share a login but use different
      // pinned role keys and independent, random pairing sessions.
      if (row.peer) return reply(409);
      if (fp === row.host || row.owner === hash) return reply(422);
      this.sql.exec("UPDATE pending SET peer=?, guest=?,guestName=? WHERE code=?",fp,hash,name,code);
      return reply(200,{peer:row.host});
    }
    const host = row.owner===hash && fp===row.host && name===row.hostName;
    const guest = row.guest===hash && fp===row.peer && name===row.guestName;
    if (!host && !guest) return reply(410);
    if (op === "cancel" && !row.approved) {
      this.sql.exec("DELETE FROM pending WHERE code=?",code);
      return reply(200);
    }
    if (op === "approve" && host && !row.approved && row.peer && h.get("X-RA-Peer") === row.peer) {
      const address = h.get("X-RA-LAN") ?? "";
      if (address.length>32) return reply(400);
      const [old]=this.sql.exec<{room:string}>("SELECT room FROM rooms WHERE host=?",name);
      if(old) this.close(old.room);
      this.sql.exec("INSERT INTO rooms VALUES (?,?,?)",row.room,name,row.guestName);
      this.sql.exec("UPDATE pending SET approved=1,address=? WHERE code=?",address,code);
      return reply(200);
    }
    if (op !== "poll") return reply(409);
    if (host && !row.peer || guest && !row.approved) return reply(202);
    const role = host ? "host" : "controller";
    const token = await ticket(host ? this.env.HOST_TOKEN : this.env.ACCESS_TOKEN,role,row.room);
    const extra = this.env.ORACLE_KEY && this.env.ORACLE_KEY.length >= 32 && this.env.ORACLE_URL ?
      {server:this.env.ORACLE_URL, secondary:await ticket(this.env.ORACLE_KEY,role,row.room)} : {};
    return reply(200,{peer:host ? row.peer : row.host, token, address:row.address, ...extra});
  }
}
