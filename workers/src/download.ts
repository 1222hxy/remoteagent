// Static browser code embedded by the landing page. Never interpolate
// response values into executable code or use URLs from the manifest.
export const downloadScript = String.raw`
const panel = document.querySelector("#transfer");
const statusText = document.querySelector("#transfer-state");
const meter = panel.querySelector("progress");
const cancel = panel.querySelector("button");
const direct = panel.querySelector("a");
let current;
const releaseInfo = async () => {
  const response = await fetch("/dl/updates/latest",{cache:"no-store",signal:AbortSignal.timeout(10000)});
  if (!response.ok) throw Error("更新信息暂不可用");
  const info = await response.json();
  if (!/^v[0-9]+[.][0-9]+[.][0-9]+$/.test(info.tag_name)) throw Error("版本无效");
  document.querySelector("#version").textContent = info.tag_name + " · 最新版本";
  return info;
};
let manifest = releaseInfo().catch(() => null);
async function verify(bytes,digest) {
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256",bytes));
  const actual = Array.from(hash,b => b.toString(16).padStart(2,"0")).join("");
  if ("sha256:"+actual !== digest) throw Error("文件校验失败，请刷新页面");
}
async function collect(stream, target, start, end, onData) {
  const reader = stream.getReader();
  try {
    while (true) {
      const {value,done} = await reader.read();
      if (done) break;
      if (start+value.length > end) throw Error("数据超过预期长度");
      target.set(value,start);
      start += value.length;
      onData(value.length);
    }
    if (start !== end) throw Error("文件未传输完整");
  } finally {
    await reader.cancel().catch(()=>{});
  }
}
async function accelerated(link,control) {
  const signal = control.signal;
  const info = await manifest || await releaseInfo();
  signal.throwIfAborted();
  const os = link.download === "RemoteAgent.exe" ? "windows" : "linux";
  const file = "remoteagent-"+info.tag_name.slice(1)+"-"+os+"-amd64.zip";
  const asset = info.assets.find(a => a.name===file);
  const app = asset?.binary;
  if (!app || !Number.isSafeInteger(asset.size) || asset.size<1 || asset.size>96*1024*1024 ||
      !Number.isSafeInteger(app.size) || app.size<1 || app.size>96*1024*1024)
    throw Error("暂无加速包");
  const archive = new Uint8Array(asset.size);
  const block = 512*1024;
  const active = new Set();
  let full, allowParallel;
  const supported = new Promise(resolve=>{allowParallel=resolve});
  let next=0, received=0, last=0;
  const started=performance.now();
  function update(n) {
    received+=n;
    const now=performance.now();
    if (now-last<150 && received<asset.size) return;
    last=now;
    const rate=received*1000/Math.max(1,now-started)/1024;
    const speed=rate>1024?(rate/1024).toFixed(1)+" MiB/s":Math.round(rate)+" KiB/s";
    meter.value=received/asset.size;
    statusText.textContent=(full?"普通下载中":"加速下载中")+" · "+Math.floor(meter.value*100)+"% · "+speed;
  }
  async function worker() {
    while (!full && next<asset.size) {
      signal.throwIfAborted();
      let pos=next;
      next+=block;
      const end=Math.min(next,asset.size);
      for (let attempt=0;!full && pos<end;attempt++) {
        const req=new AbortController();
        const stop=()=>req.abort();
        active.add(stop);
        signal.addEventListener("abort",stop);
        const timeout=setTimeout(stop,45000);
        try {
          const range=pos+"-"+(end-1);
          const r=await fetch("/dl/updates/"+file,{headers:{Range:"bytes="+range},signal:req.signal,redirect:"error",cache:"no-store"});
          if (full) { stop(); return; }
          if (r.status===200 || r.status===416) {
            // Reuse an ignored Range's full body. If the server rejected
            // the range, try the same pinned archive once without Range.
            full={body:r.status===200?r.body:null,req,stop};
            if (r.status===416) r.body?.cancel().catch(()=>{});
            for (const abort of active) if (abort!==stop) abort();
            return;
          }
          if (r.status!==206 || r.headers.get("Content-Range")!=="bytes "+range+"/"+asset.size) {
            stop();
            throw Error("分段响应异常");
          }
          allowParallel();
          await collect(r.body,archive,pos,end,n=>{pos+=n;update(n)});
          break;
        } catch (e) {
          signal.throwIfAborted();
          if (full) return;
          if (attempt>=2 || pos===end) throw Error("加速下载中断，请重试");
          await new Promise(resolve=>setTimeout(resolve,250*(attempt+1)));
          signal.throwIfAborted();
        } finally {
          clearTimeout(timeout);
          active.delete(stop);
          if (full?.stop!==stop) signal.removeEventListener("abort",stop);
        }
      }
    }
  }
  // Use the first real block as the probe. Start the other five as soon
  // as its headers arrive, without waiting for the body.
  const first=worker();
  await Promise.race([first,supported]);
  if (!full) await Promise.all([first,...Array.from({length:5},worker)]);
  signal.throwIfAborted();
  if (full) {
    // Wait for all segment writers to exit before overwriting the buffer.
    received=last=0;
    meter.value=0;
    statusText.textContent="普通下载中…";
    const timeout=setTimeout(full.stop,300000);
    try {
      if (!full.body) {
        const r=await fetch("/dl/updates/"+file,{signal:full.req.signal,redirect:"error",cache:"no-store"});
        if (r.status!==200 || !r.body) throw Error("普通下载失败，请重试");
        full.body=r.body;
      }
      await collect(full.body,archive,0,asset.size,update);
    } finally {
      clearTimeout(timeout);
      signal.removeEventListener("abort",full.stop);
    }
  }
  signal.throwIfAborted();
  statusText.textContent="正在校验并解压…";
  await verify(archive,asset.digest);
  const compressed=archive.subarray(app.offset,app.offset+app.compressed);
  const stream=new Blob([compressed]).stream().pipeThrough(new DecompressionStream("deflate-raw"));
  const binary=new Uint8Array(app.size);
  await collect(stream,binary,0,app.size,()=>signal.throwIfAborted());
  await verify(binary,app.digest);
  signal.throwIfAborted();
  const save=document.createElement("a");
  save.href=URL.createObjectURL(new Blob([binary],{type:"application/octet-stream"}));
  save.download=link.download;
  document.body.append(save);
  save.click();
  save.remove();
  setTimeout(()=>URL.revokeObjectURL(save.href),60000);
  statusText.textContent="已校验 · "+link.download+" 已交给浏览器保存";
}
cancel.addEventListener("click",()=>current?.abort());
for (const link of document.querySelectorAll(".links a[download]")) {
  link.addEventListener("click",async event=>{
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey ||
        !window.DecompressionStream || !window.crypto?.subtle || !AbortSignal.timeout) return;
    try { new DecompressionStream("deflate-raw"); } catch { return; }
    event.preventDefault();
    current?.abort();
    const control=new AbortController();
    current=control;
    panel.hidden=false;
    direct.href=link.href;
    direct.download=link.download;
    meter.value=0;
    cancel.hidden=false;
    statusText.textContent="正在连接下载节点…";
    try {
      await accelerated(link,control);
    } catch(e) {
      if(current!==control) return;
      statusText.textContent=control.signal.aborted?"已取消下载":(e.message || "下载中断");
      control.abort();
    } finally {
      if (current===control) {cancel.hidden=true;current=null;}
    }
  });
}
direct.addEventListener("click",()=>current?.abort());
`;
