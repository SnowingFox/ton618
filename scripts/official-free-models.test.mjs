import { afterAll, beforeAll, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Free Official models on the real pages, with invented answers of the server (TON-490).
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const at = (min) => new Date(Date.now() - min * 60_000).toISOString();
const day = (n) => at(n * 1440).slice(0, 10);
const TITLES = ["Readme", "Checkout", "Prices", "Search", "Payments", "Emails", "Uploads"];
const row = (i, patch = {}) => ({ id: `sbx_${i}`, threadId: `th-${i}`, threadCode: `TH-${i}`, threadTitle: TITLES[i], memoryMb: 4096, state: "running", working: i === 0, since: at(5), used: true, useCount: 3, failure: 0, savesFirst: true, ...patch });
const paused = row(6, { state: "paused", working: false, keepUntil: "2096-12-30T10:00:00Z" });
const MEMORY = { usedMb: 24576, allowedMb: 204800, sandboxes: [...Array.from({ length: 6 }, (_, i) => row(i)), paused] };
const USAGE = {
  from: at(2880), to: at(0), seconds: 3900, unitSeconds: 7800, freeUnitSeconds: 7800, planUnitSeconds: 0, paidUnitSeconds: 0, started: 5, peakMemoryMb: 12288, micros: 88_000,
  days: [{ date: day(1), seconds: 1200, sandboxes: 1 }, { date: day(0), seconds: 2700, sandboxes: 4 }],
  threads: [...Array.from({ length: 6 }, (_, i) => ({ threadId: `th-${i}`, threadCode: `TH-${i}`, threadTitle: TITLES[i], seconds: 600, unitSeconds: 1200, sandboxes: 1, micros: 10_000, lastSandboxId: `sbx_${i}` })), { seconds: 300, unitSeconds: 600, sandboxes: 2, micros: 0 }],
  sizes: [{ vcpu: 2, memoryMb: 4096, seconds: 3900, sandboxes: 5 }],
};
const sandbox = (id, patch = {}) => ({ id, kind: "thread", threadId: "th-1", thread: { id: "th-1", code: "TH-1", title: TITLES[1] }, provider: "agent37", requestId: `req_${id}`, size: "small", state: "killed", display: "ended", requestedAt: at(90), startedAt: at(90), endedAt: at(30), endReason: "request", runSeconds: 600, costMicros: 0, runs: 1, ...patch });
const SUMMARY = {
  from: at(2880), to: at(0), bucket: "day", source: "all", timeZone: "UTC", planId: "free", planName: "Free", period: { start: at(2880), end: at(-2880), daysLeft: 2 },
  allowances: [], totals: { billedMicros: 0, modelBilledMicros: 0, machineBilledMicros: 0, estApiMicros: 0, tokens: 0, cacheReadShare: 0, unpricedTokens: 0, unpricedModels: [] }, buckets: [], splits: { model: [], member: [], private: [] },
  cloud: { seconds: 36_000, sandboxes: 12, micros: 0, secondsSeries: [], microsSeries: [], includedSeconds: 0, includedRemaining: 0 },
};
const CONFIG = { enabled: true, provider: { id: "agent37", label: "Agent37", available: true, pause: true, metrics: false, logs: false }, sizes: [{ id: "small", label: "Small", vcpu: 2, memoryMb: 4096, diskMb: 20480 }], defaultSize: "small", limits: {}, running: 1, services: [] };

async function open(path, { role = "member", operator = false, workspaceKind = "team", answers = {}, width = 1440, workspaces, timezoneId } = {}) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce", timezoneId });
  const posts = [], asked = [], errors = [];
  const api = { "/api/cloud": CONFIG, "/api/cloud/memory": MEMORY, "/api/usage/sandboxes": USAGE, "/api/usage/summary": SUMMARY, "/api/cloud/sandboxes": { sandboxes: [sandbox("sbx_1"), sandbox("sbx_9")] }, "/api/cloud/sandboxes/sbx_1": { sandbox: sandbox("sbx_1"), events: [], canManage: false, provider: CONFIG.provider }, ...answers };
  let events;
  await context.addInitScript(() => { window.liveWorkspace = true; });
  await context.routeWebSocket(/.*/, (ws) => { if (new URL(ws.url()).pathname === "/ws/events") events = ws; });
  await context.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (request.method() !== "GET") {
      posts.push([p, request.postDataJSON(), request.headers()["x-workspace-id"]]);
      return route.fulfill({ json: p === "/api/workspaces/switch" ? workspaces.find((w) => w.id === request.postDataJSON().workspaceId) : {} });
    }
    asked.push(p + url.search);
    if (p === "/api/auth/me" || p === "/api/auth/whoami") return route.fulfill({ json: { userId: "u-me", kind: "user", role, operator, workspaceKind, name: "Me", workspaces, workspaceId: workspaces?.[0].id } });
    if (p === "/api/workspaces" && workspaces) return route.fulfill({ json: workspaces });
    if (typeof api[p] === "function") return api[p](route);
    if (api[p]) return route.fulfill({ json: api[p] });
    if (p in api) return route.fulfill({ status: 404, json: { code: "not_found", error: "not found" } }); // a server without this route
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(`https://fixture.invalid${path}`);
  return { page, posts, asked, errors, billingUpdated: () => events.send(JSON.stringify({ workspaceId: "ws", type: "billing.updated" })), modelsUpdated: () => events.send(JSON.stringify({ workspaceId: "ws", type: "providers.updated" })), section: page.locator("#sandboxes"), where: () => { const u = new URL(page.url()); return u.pathname + u.search + u.hash; }, close: () => context.close() };
}

const resetsAt="2097-01-01T00:00:00Z"; // the app compares it with today
const entry=(id,name,rate)=>({id:"official:"+id,key:"official/"+id,routeKind:"official",routeId:"official",name,maker:"deepseek",provider:"deepseek",harnesses:["claude-code","opencode"],badge:"Official",routeLabel:"Official",providerModelId:id,efforts:["low","medium","high"],pricing:{inputPer1M:0.15,outputPer1M:0.6,cacheReadPer1M:rate}});
const flash=entry("deepseek/deepseek-v4.1-flash-1214","DeepSeek V4.1 Flash 1214",0.003);
const pro=entry("deepseek/deepseek-v4-pro-0813","DeepSeek V4 Pro 0813",0.044);pro.pricing.inputPer1M=1.32;pro.pricing.outputPer1M=3.96;
const plan={id:"free",name:"Free",monthlyPriceMicros:0,includedMachineMinutes:0,includedModelMicros:0,memoryCapGb:0,maxSize:"",apiRpm:30,sortOrder:0};
function scenario({balance=0,left=620000,cap=false,allowance=true,official=true,op=false,cloud=false,checkout="stripe",models=[flash,pro]}={}){
 const modelFree=allowance?{micros:1000000,left,resetsAt}:undefined;
 const modelFreeService=op?{usedMicros:3420000,heldMicros:60000,capMicros:10000000,resetsAt}:undefined;
 const account={workspaceId:"ws",planId:"free",plan,balanceMicros:balance,billingEnforced:true,checkout,outOfCredits:balance<=0,outOfCreditsPolicy:"block",officialRoutes:official,operator:op,modelFree,modelFreeService,officialPausedUntil:cap?resetsAt:undefined,periodStart:"2026-12-01T00:00:00Z",periodEnd:resetsAt,modelMicrosUsed:0,modelMicrosIncluded:0,machineMinutesIncluded:0,machineMinutesUsed:0};
 const credit={key:"credits",unit:"micros",label:"Workspace credits",remaining:balance,total:balance,balanceMicros:balance,fractionLeft:balance?1:0,resetsAt,runsOutFirst:false};
 const minutes={key:"machine_minutes",unit:"minutes",label:"Machine minutes",remaining:0,total:0,fractionLeft:0,resetsAt,runsOutFirst:false};
 return {"/api/models":models,"/api/cloud":{...CONFIG,enabled:cloud},"/api/billing/account":account,"/api/billing/plans":[plan],"/api/usage/summary":{...SUMMARY,allowances:[credit,minutes]}};
}
for(const [name,options,yes,no] of [
 ["free",{width:390},["Free Official models","$0.62 left","starts again Jan 1"],["Official models need credits"]],
 ["with balance",{balance:17000000},["$17 left","$0.62 of $1 left"],["need credits"]],
 ["personal limit",{left:0},["$0 left","Used up for this month"],["$0.62 left"]],
 ["service cap",{cap:true},["$0 left","Used up for this month"],["$0.62 left"]],
 ["cap with balance",{balance:17000000,cap:true},["$17 left","Free models are used up for this month. Official models start again Jan 1"],["$0.62 of $1 left","Official models need credits"]],
 ["cap with balance and nothing free",{balance:17000000,cap:true,allowance:false},["$17 left","Free models are used up for this month. Official models start again Jan 1"],["Official models need credits"]],
 ["off",{official:false,allowance:false},[],["Official models","Workspace credits","Manage billing"]],
 ["legacy",{allowance:false},["Workspace credits"],["Free Official models"]],
 ["free model but cloud needs credits",{cloud:true},["Cloud pauses until","$0.62 left"],["Official models and Cloud pause"]],
 ["subcent",{left:4000},["<$0.01 left"],["$0.00 left"]],
 ["subcent with balance",{left:4000,balance:17000000},["<$0.01 of $1 left"],["$0.00 of $1 left"]],
]){
 test("Usage "+name,async()=>{
  const t=await open("/settings/usage",{answers:scenario(options),width:options.width||1440,timezoneId:"America/Los_Angeles"});
  try{
   await t.page.getByText("Spend and tokens",{exact:true}).waitFor();
   if(yes[0])await t.page.getByText(yes[0]).first().waitFor();
   await t.page.waitForTimeout(yes[0]?120:500);
   const body=await t.page.locator("body").innerText();

   expect(t.errors).toEqual([]);for(const x of yes)expect(body).toContain(x);for(const x of [...no,"Cloud time"])expect(body).not.toContain(x);
   // The other card of "What's left" is in the other tab.
   await t.page.getByRole("tab",{name:"Sandboxes",exact:true}).click();await t.page.getByText("Cloud time",{exact:true}).waitFor();
   expect(await t.page.locator("body").innerText()).not.toContain("Workspace credits");
  }finally{await t.close()}
 });
}
for(const zone of ["Asia/Singapore","America/Los_Angeles"])test("operator "+zone,async()=>{
 const t=await open("/admin/billing",{role:"owner",operator:true,workspaceKind:"team",answers:scenario({op:true}),timezoneId:zone});
 try{
  await t.page.getByText("Credit sources",{exact:true}).first().waitFor();await t.page.waitForTimeout(300);
  const card=t.page.locator('[data-slot="free-models-service"]');
  expect(t.errors).toEqual([]);expect(await card.count()).toBe(1);
  const body=await t.page.locator("body").innerText();expect(body).toContain("$3.42 of $10.00 spent");expect(body).toContain("$0.06 held");expect(body).toContain("Whole service · starts again Jan 1, 2097");
 }finally{await t.close()}
});
// The numbers of the whole service are the operator's: a workspace owner doesn't get to the page (TON-620).
test("a workspace owner who isn't the operator is sent to /new",async()=>{
 const t=await open("/admin/billing",{role:"owner",operator:false,workspaceKind:"team",answers:scenario({op:false})});
 try{
  await t.page.waitForURL((url)=>url.pathname==="/new");await t.page.waitForTimeout(300);
  expect(t.errors).toEqual([]);expect(await t.page.locator('[data-slot="admin-layout"], [data-slot="free-models-service"]').count()).toBe(0);
 }finally{await t.close()}
});
const officialKeys={"/api/models":[flash,pro],"/api/targets":[{id:"local",name:"Mac",kind:"local",status:"online",defaultCwd:"/repo"}],"/api/gateway/status":{officialAvailable:true,officialConfigured:true,officialOff:false}};
for(const [code,message,action] of [
 ["free_models_used_up","Free models are used up for this month","Use a different model"],
 ["free_models_too_little","This call costs more than what is left this month","Pick a cheaper model"],
 ["route_mismatch","Claude Opus 5.5 isn't offered on Official any more. Pick a model to continue.","Use a different model"],
])for(const width of [1440,390])test(code+" "+width,async()=>{
 const modelKey=code==="route_mismatch"?"official/anthropic/claude-opus-5-5":flash.key;
 const t0=at(1);
 const thread={id:"th-a",code:"TH-1",title:"Example",workspaceId:"ws",targetId:"local",cwd:"/repo",harness:"claude-code",modelKey,routeId:"official",effort:"high",status:"idle",permissionMode:"default",createdByUserId:"u-me",createdAt:t0,updatedAt:t0,lastActivityAt:t0};
 const turn={id:"turn-1",threadId:thread.id,userMessage:"Example question",senderUserId:"u-me",harness:thread.harness,modelKey,routeId:"official",status:"failed",errorCode:code,errorMessage:message,startedAt:t0,completedAt:t0};
 const data={...scenario({cap:code==="free_models_used_up",left:code==="free_models_too_little"?100:620000}),...officialKeys,"/api/threads":[thread],"/api/threads/th-a":{thread,latestSeq:5,totalTurns:1,liveActive:false,turns:[turn],blocks:[]}};
 const t=await open("/threads/th-a",{answers:data,width,role:"owner"});
 try{
   await t.page.waitForTimeout(480);
   const line=t.page.locator('[data-slot="turn-error-card"]');
   const body=await t.page.locator("body").innerText();
   expect(await line.count()).toBe(1);expect(await line.getAttribute("data-tone")).toBe("neutral");
   expect(await line.innerText()).toContain(code==="free_models_too_little"?"This costs more than is left this month":message.split(". Pick")[0]);
   await line.getByRole("button",{name:action}).click();
   await t.page.getByPlaceholder("Search models").waitFor({timeout:2000});
   expect(t.errors).toEqual([]);expect(t.posts.filter(([p])=>p.endsWith("/turns"))).toHaveLength(0);
   if(code==="free_models_used_up")expect(body.split(message).length-1).toBe(1);
   // At the cap of the service credits don't help, so nothing offers them.
   if(code==="free_models_used_up"){expect(body).toContain("Official models start again on Jan 1");expect(body).not.toContain("Add credits");expect(body).not.toContain("Credits go on now")}
   // The transcript has said it, so the composer doesn't say it again.
   if(code==="route_mismatch"){expect(body.split("isn't offered on Official any more").length-1).toBe(1);expect(await t.page.locator('[data-slot="retired-model-notice"]').count()).toBe(0)}
   if(code==="free_models_too_little" && width===390)expect(body).not.toContain("A cheaper model, like DeepSeek V4.1 Flash");
   if(code==="free_models_too_little" && width===1440){
     const detail=t.page.locator('[data-slot="picker-detail-card"]');
     await detail.getByText("$0.003",{exact:true}).waitFor({timeout:2000});
     await t.page.getByPlaceholder("Search models").fill("0813");
     await t.page.getByText(pro.name,{exact:true}).first().hover({timeout:2000});
     await detail.getByText(pro.name,{exact:true}).first().waitFor({timeout:2000});

     expect(await detail.innerText()).toContain("$0.044");
   }
 }finally{await t.close()}
});

for(const [name,opts,modelKey,shouldSend] of [
 ["retired model after a successful turn",{width:1440,retired:true},"official/anthropic/claude-opus-5-5",false],
 ["retired model after a successful turn (phone)",{width:390,retired:true},"official/anthropic/claude-opus-5-5",false],
 ["cap and no credits",{cap:true},flash.key,false],
 ["cap with credits",{cap:true,balance:17000000},flash.key,true],
 ["no credits with free left",{},flash.key,true],
])test("new message on existing thread "+name,async()=>{
 const t0=at(1);
 const thread={id:"th-a",code:"TH-1",title:"Example",workspaceId:"ws",targetId:"local",cwd:"/repo",harness:"claude-code",modelKey,routeId:"official",effort:"high",status:"idle",permissionMode:"default",createdByUserId:"u-me",createdAt:t0,updatedAt:t0,lastActivityAt:t0};
 const turns=[{id:"turn-before",threadId:thread.id,userMessage:"Previous successful question",senderUserId:"u-me",harness:thread.harness,modelKey,routeId:"official",status:"completed",startedAt:t0,completedAt:t0}];
 const data={...scenario(opts),...officialKeys,"/api/threads":[thread],"/api/threads/th-a":{thread,latestSeq:5,totalTurns:1,liveActive:false,turns,blocks:[]}};
 const t=await open("/threads/th-a",{answers:data,role:"member",width:opts.width||1440});
 try{
   const editor=t.page.locator("textarea:visible").first();
   await editor.waitFor();await t.page.waitForTimeout(350);
   await t.page.route("**/api/threads/th-a/turns",async route=>{
     t.posts.push(["/api/threads/th-a/turns",route.request().postDataJSON()]);
     await route.fulfill({status:503,json:{code:"busy",error:"Try again later",message:"Try again later"}});
   });
   await editor.fill("Keep this draft");await editor.press("Enter");await t.page.waitForTimeout(500);
   const calls=t.posts.filter(([p])=>p.endsWith("/turns"));

   expect(t.errors).toEqual([]);expect(calls.length).toBe(shouldSend?1:0);
   if(opts.cap&&!opts.balance){
     const box=t.page.locator('[data-slot="official-used-up"]');
     expect(await box.innerText()).toContain("Free models are used up for this month");expect(await box.innerText()).not.toContain("credits");
     await box.getByRole("button",{name:"Pick another model"}).click();await t.page.getByPlaceholder("Search models").waitFor({timeout:2000});
   }
   if(shouldSend){expect(calls[0][1].modelKey).toBe(modelKey);expect(calls[0][1].routeId).toBe("official");}
   expect(await editor.inputValue()).toBe("Keep this draft");
   if(opts.retired){
     const body=await t.page.locator("body").innerText();
     await t.page.getByText("Select model",{exact:true}).first().click({timeout:1600});
     await t.page.getByPlaceholder("Search models").waitFor({timeout:1800});
     expect(body.split("Claude Opus 5.5 isn't offered on Official any more").length-1).toBe(1);
     expect(await t.page.locator('[data-slot="retired-model-notice"]').count()).toBe(1);
   }
 }finally{await t.close()}
});

// Where credits don't help, nothing leads to a payment (TON-490).
const freeCloud={minutes:1200,left:600,resetsAt};
for(const width of [390,1440])for(const [name,opts,patch,pays] of [
 ["the cap",{cap:true},{},false],
 ["the cap with free Cloud time",{cap:true,cloud:true},{cloudFree:freeCloud},false],
 ["the cap where nothing is free",{cap:true,allowance:false},{},false],
 ["the cap, and Cloud needs money",{cap:true,cloud:true},{},true],
 ["only their own allowance is used up",{left:0},{},true],
])test("Usage leads to a payment: "+name+" "+width,async()=>{
 const answers=scenario(opts);Object.assign(answers["/api/billing/account"],{stripeConfigured:true,checkout:"stripe"},patch);
 const t=await open("/settings/usage",{answers,width,role:"owner"});
 try{
  const line=t.page.locator('[data-slot="usage-credits-notice"]');await line.waitFor();
  expect(await line.getByRole("link",{name:"Add credits"}).count()).toBe(pays?1:0);expect(t.errors).toEqual([]);
 }finally{await t.close()}
});
// The refusal can be here before the account is read again. The line, the send and the sheet must agree all the same.
for(const width of [390,1440])for(const allowance of [false,true])for(const [name,paused,lastMonth,pays] of [
 ["the account says it too",true,false,false],
 ["the account is still the old one",false,false,false],
 ["it was last month",false,true,true],
])test("refused at the cap: "+name+", "+(allowance?"their allowance is used up ":"nothing is free ")+width,async()=>{
 const t0=lastMonth?at(45*1440):at(1);
 const thread={id:"th-a",code:"TH-1",title:"Example",workspaceId:"ws",targetId:"local",cwd:"/repo",harness:"claude-code",modelKey:flash.key,routeId:"official",effort:"high",status:"idle",permissionMode:"default",createdByUserId:"u-me",createdAt:t0,updatedAt:t0,lastActivityAt:t0};
 const turn={id:"turn-1",threadId:thread.id,userMessage:"Example question",senderUserId:"u-me",harness:thread.harness,modelKey:flash.key,routeId:"official",status:"failed",errorCode:"free_models_used_up",errorMessage:"Free models are used up for this month",startedAt:t0,completedAt:t0};
 const answers={...scenario({cap:paused,allowance,left:0}),...officialKeys,"/api/threads":[thread],"/api/threads/th-a":{thread,latestSeq:5,totalTurns:1,liveActive:false,turns:[turn],blocks:[]}};
 Object.assign(answers["/api/billing/account"],{stripeConfigured:true,checkout:"stripe"});
 const t=await open("/threads/th-a",{answers,width,role:"owner"});
 try{
  await t.page.locator('[data-slot="turn-error-card"]').waitFor();await t.page.waitForTimeout(300);
  expect((await t.page.locator("body").innerText()).includes("Add credits")).toBe(pays);
  const editor=t.page.locator("textarea:visible").first();await editor.fill("Keep this draft");await editor.press("Enter");
  const box=t.page.getByRole("dialog");await box.waitFor();
  expect(await box.getByRole("button",{name:"Add $20",exact:true}).count()).toBe(pays?1:0);
  expect(await t.page.locator('[data-slot="official-used-up"]').count()).toBe(pays?0:1);
  expect(await editor.inputValue()).toBe("Keep this draft");expect(t.posts.filter(([p])=>p.endsWith("/turns")||p.includes("checkout"))).toHaveLength(0);expect(t.errors).toEqual([]);
 }finally{await t.close()}
});

// The dialog is open when the account changes under it.
const ownKey={...flash,id:"byok:own",key:"byok-1/deepseek-v4.1-flash",routeKind:"byok",routeId:"byok-1",badge:"BYOK",routeLabel:"Own key"};
for(const width of [390,1440])for(const [name,known,cloud,pays] of [
 ["the account knew the cap",true,false,false],
 ["only the refusal knew it",false,false,false],
 ["a payment for Cloud stays open",true,true,true],
])test("another admin adds credits while the dialog is open: "+name+" "+width,async()=>{
 const t0=at(1),modelKey=cloud?ownKey.key:flash.key,routeId=cloud?ownKey.routeId:"official";
 const thread={id:"th-a",code:"TH-1",title:"Example",workspaceId:"ws",targetId:"local",cwd:"/repo",...(cloud?{runOn:"cloud"}:{}),harness:"claude-code",modelKey,routeId,effort:"high",status:"idle",permissionMode:"default",createdByUserId:"u-me",createdAt:t0,updatedAt:t0,lastActivityAt:t0};
 const turn={id:"turn-1",threadId:thread.id,userMessage:"Example question",senderUserId:"u-me",harness:thread.harness,modelKey,routeId,status:cloud?"completed":"failed",...(cloud?{}:{errorCode:"free_models_used_up",errorMessage:"Free models are used up for this month"}),startedAt:t0,completedAt:t0};
 const answers={...scenario({cap:known,left:0,cloud}),...officialKeys,"/api/models":[flash,ownKey],"/api/threads":[thread],"/api/threads/th-a":{thread,latestSeq:5,totalTurns:1,liveActive:false,turns:[turn],blocks:[]}};
 const account=answers["/api/billing/account"];Object.assign(account,{stripeConfigured:true,checkout:"stripe"});
 const t=await open("/threads/th-a",{answers,width,role:"owner"});
 try{
  const editor=t.page.locator("textarea:visible").first();await editor.waitFor();await t.page.waitForTimeout(300);
  await editor.fill("Keep this draft");await editor.press("Enter");
  const box=t.page.getByRole("dialog"),pay=box.getByRole("button",{name:"Add $20",exact:true});await box.waitFor();
  expect(await pay.count()).toBe(pays?1:0);
  Object.assign(account,{officialPausedUntil:resetsAt,balanceMicros:20_000_000,outOfCredits:false});
  const read=t.page.waitForResponse("**/api/billing/account");t.billingUpdated();await read;await t.page.waitForTimeout(400);
  expect(await pay.count()).toBe(pays?1:0);expect(await t.page.locator('[data-slot="official-used-up"]').count()).toBe(pays?0:1);
  expect(await editor.inputValue()).toBe("Keep this draft");expect(t.posts.filter(([p])=>p.endsWith("/turns")||p.includes("checkout"))).toHaveLength(0);expect(t.errors).toEqual([]);
 }finally{await t.close()}
});

// What Settings says about Official to somebody who has none of its models, or who can't buy anything (TON-502).
const own={...flash,id:"byok:own",key:"byok-1/deepseek-v4.1-flash",routeKind:"byok",routeId:"byok-1",badge:"BYOK",routeLabel:"Own key"};
const gateway=(over={})=>({"/api/gateway/status":{officialAvailable:true,officialConfigured:true,officialOff:false,...over}});
for(const width of [390,1440])for(const [name,opts,yes,no] of [
 ["no Official model",{models:[own],allowance:false},[],["Official models","credits"]],
 ["no Official model, and Cloud needs money",{models:[own],allowance:false,cloud:true},["Cloud pauses until you add credits"],["Official models"]],
 ["nothing can be bought",{checkout:"unavailable",left:0},["Your free Official models are used up","They start again on Jan 1."],["Add credits","with credits","plan renews"]],
 ["nothing can be bought and nothing is free",{checkout:"unavailable",allowance:false},["Official models need credits","They pause for now. Credits can't be bought on this server yet."],["Add credits","plan renews"]],
])test("Usage, "+name+" "+width,async()=>{
 const t=await open("/settings/usage",{answers:scenario(opts),width});
 try{
  await t.page.getByText("Spend and tokens",{exact:true}).waitFor();await t.page.waitForTimeout(400);
  const line=(await t.page.locator('[data-slot="usage-credits-notice"]').allInnerTexts()).join(" ");
  expect(Boolean(line)).toBe(yes.length>0);for(const x of yes)expect(line).toContain(x);for(const x of no)expect(line).not.toContain(x);expect(t.errors).toEqual([]);
 }finally{await t.close()}
});
for(const width of [390,1440])for(const [name,models,none] of [["none for this person",[own],true],["one for this person",[flash,own],false]])test("a thread on Official without credits, "+name+" "+width,async()=>{
 const t0=at(1);
 const thread={id:"th-a",code:"TH-1",title:"Example",workspaceId:"ws",targetId:"local",cwd:"/repo",harness:"claude-code",modelKey:flash.key,routeId:"official",effort:"high",status:"idle",permissionMode:"default",createdByUserId:"u-me",createdAt:t0,updatedAt:t0,lastActivityAt:t0};
 const turn={id:"turn-1",threadId:thread.id,userMessage:"Example question",senderUserId:"u-me",harness:thread.harness,modelKey:flash.key,routeId:"official",status:"completed",startedAt:t0,completedAt:t0};
 const t=await open("/threads/th-a",{answers:{...scenario({models,allowance:false}),"/api/targets":officialKeys["/api/targets"],...gateway(),"/api/threads":[thread],"/api/threads/th-a":{thread,latestSeq:5,totalTurns:1,liveActive:false,turns:[turn],blocks:[]}},role:"owner",width});
 try{
  const editor=t.page.locator("textarea:visible").first();await editor.waitFor();await t.page.waitForTimeout(400);
  const why=t.page.locator('[data-slot="retired-model-notice"]');
  expect(await t.page.locator('[data-slot="credits-notice"]').count()).toBe(none?0:1);expect(await why.count()).toBe(none?1:0);
  await editor.fill("Keep this draft");await editor.press("Enter");await t.page.waitForTimeout(400);
  expect(t.posts.filter(([p])=>p.endsWith("/turns"))).toHaveLength(0);expect(await t.page.getByRole("dialog").count()).toBe(none?0:1);expect(await editor.inputValue()).toBe("Keep this draft");
  if(none){expect(await why.innerText()).toContain("Official has no models for you yet");await why.getByRole("button",{name:"Pick model"}).click();await t.page.getByPlaceholder("Search models").waitFor()}
  expect(t.errors).toEqual([]);
 }finally{await t.close()}
});
for(const width of [390,1440])for(const [name,models,status,yes,no] of [
 ["models for this person",[flash,own],{},["Connected"],["No models yet"]],
 ["none for this person",[own],{},["No models yet","It has no models for you yet.","Add an API key under Your models."],["Connected","at list price"]],
 ["the gateway is away",[{...flash,unavailable:true},own],{officialAvailable:false},["Unavailable"],["Connected","No models yet"]],
])test("Settings > Models, "+name+" "+width,async()=>{
 const t=await open("/settings/models",{answers:{...scenario({models}),...gateway(status)},width});
 try{
  const card=t.page.locator("section",{has:t.page.getByText("Official models",{exact:true})}).last();await card.waitFor();await t.page.waitForTimeout(400);
  const text=await card.innerText();
  for(const x of yes)expect(text).toContain(x);for(const x of no)expect(text).not.toContain(x);expect(t.errors).toEqual([]);
 }finally{await t.close()}
});

// The sheet is open when the model list arrives, changes or fails: a payment for Official needs a model that is there.
for(const width of [390,1440])for(const [name,first,then,cloud,before,after] of [
 ["the list comes late, with none for this person","held",[own],false,"official-unknown","official-none"],
 ["the list comes late, with one for this person","held",[flash,own],false,"official-unknown","pay"],
 ["the last Official model goes",[flash,own],[own],false,"pay","official-none"],
 ["the last Official model goes, and Cloud needs money",[flash,own],[own],true,"pay","pay"],
 ["the list can't be loaded, then it can","fails",[flash,own],false,"official-unknown","pay"],
 ["the list can't be loaded, and Cloud needs money","fails",[own],true,"pay","pay"],
])test("an open payment sheet: "+name+" "+width,async()=>{
 let entries=first,release;const gate=new Promise(r=>{release=r});
 const list=async route=>{
  if(entries==="held")await gate;
  return entries==="fails"?route.fulfill({status:503,json:{code:"unavailable",error:"no list"}}):route.fulfill({json:entries});
 };
 const t0=at(1);
 const thread={id:"th-a",code:"TH-1",title:"Example",workspaceId:"ws",targetId:"local",cwd:"/repo",...(cloud?{runOn:"cloud"}:{}),harness:"claude-code",modelKey:flash.key,routeId:"official",effort:"high",status:"idle",permissionMode:"default",createdByUserId:"u-me",createdAt:t0,updatedAt:t0,lastActivityAt:t0};
 const turn={id:"turn-1",threadId:thread.id,userMessage:"Example question",senderUserId:"u-me",harness:thread.harness,modelKey:flash.key,routeId:"official",status:"completed",startedAt:t0,completedAt:t0};
 const t=await open("/threads/th-a",{answers:{...scenario({allowance:false,cloud}),"/api/models":list,"/api/targets":officialKeys["/api/targets"],...gateway(),"/api/threads":[thread],"/api/threads/th-a":{thread,latestSeq:5,totalTurns:1,liveActive:false,turns:[turn],blocks:[]}},role:"owner",width});
 try{
  const editor=t.page.locator("textarea:visible").first(),box=t.page.getByRole("dialog"),pay=box.getByRole("button",{name:"Add $20",exact:true});
  const shows=async what=>{await (what==="pay"?pay:t.page.locator(`[data-slot="${what}"]`)).waitFor();expect(await pay.count()).toBe(what==="pay"?1:0)};
  await editor.waitFor();await t.page.waitForTimeout(400);
  await editor.fill("Keep this draft");await editor.press("Enter");await shows(before);
  entries=then;release();
  if(before==="official-unknown"&&first==="fails")await box.getByRole("button",{name:"Try again"}).click();else if(first!=="held")t.modelsUpdated();
  await t.page.waitForTimeout(400);await shows(after);
  if(after==="official-none"){await box.getByRole("button",{name:"Pick model"}).click();await t.page.getByPlaceholder("Search models").waitFor()}
  if(cloud)expect(await box.innerText()).not.toContain("Official models");
  expect(await editor.inputValue()).toBe("Keep this draft");expect(t.posts.filter(([p])=>p.endsWith("/turns")||p.includes("checkout"))).toHaveLength(0);expect(t.errors).toEqual([]);
 }finally{release();await t.close()}
});
for(const path of ["/settings/models","/settings/usage"])test("the model list can't be loaded, "+path,async()=>{
 let failed;const answered=new Promise(r=>{failed=r});
 const t=await open(path,{answers:{...scenario({allowance:false}),...gateway(),"/api/models":async route=>{await route.fulfill({status:503,json:{code:"unavailable",error:"no list"}});failed()}},role:"owner"});
 try{
  await answered;await t.page.waitForTimeout(400); // this page asks only once
  if(path.endsWith("models"))await t.page.getByText("Not checked",{exact:true}).waitFor();
  const body=await t.page.locator("body").innerText();
  for(const x of ["Connected","Official models need credits","Add credits","No models yet"])expect(body).not.toContain(x);expect(t.errors).toEqual([]);
 }finally{await t.close()}
});
