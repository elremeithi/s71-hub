"""Offline Alarms asset integration test with a synthetic Android bridge, no account/network."""
from pathlib import Path
from playwright.sync_api import sync_playwright

fixture = r"""
let state=JSON.parse(sessionStorage.getItem('alarmState')||'{"alarms":[],"volume":65,"queue":[]}')
let cities=JSON.parse(sessionStorage.getItem('worldState')||'[]')
const catalog=[{zone:'Asia/Dubai',name:'Abu Dhabi'},{zone:'Asia/Tokyo',name:'Tokyo'},{zone:'America/New_York',name:'New York'}]
const snap=(zone,name)=>({zone,name,time:zone==='Asia/Tokyo'?'21:30:00':'13:30:00',date:'Tue, 1 Dec 2026',offset:zone==='Asia/Tokyo'?'UTC+09:00':'UTC+04:00',dayShift:zone==='Asia/Tokyo'?1:0})
window.Native={
 read:()=>JSON.stringify(state),write:(prev,value)=>{if(prev!==JSON.stringify(state))return false;state=JSON.parse(value);sessionStorage.setItem('alarmState',value);return true;},
 display:()=>{},sample:()=>{},theme:()=>{},access:()=>"[true,true,true,true]",timerFullscreen:()=>{},
 worldClockRead:()=>JSON.stringify(cities),worldClockWrite:raw=>{cities=JSON.parse(raw);sessionStorage.setItem('worldState',raw);return true},
 worldClockSearch:q=>JSON.stringify(catalog.filter(c=>(c.name+' '+c.zone).toLowerCase().includes(q.toLowerCase()))),
 worldClockCitySearch:(q,generation)=>{setTimeout(()=>window.wcCatalogResults(generation,JSON.stringify(q.toLowerCase()==='sharjah'?[{zone:'Asia/Dubai',name:'Sharjah',detail:'AE'}]:[])),50)},
 worldClockNow:()=>JSON.stringify({local:snap('UTC','Local'),clocks:cities.map(c=>snap(c.zone,c.name))})
}
"""
path = Path(__file__).parents[1] / "app/src/main/assets/alarms/index.html"
with sync_playwright() as p:
    browser=p.chromium.launch(executable_path="/workspace/scratch/023dd128e07a/checks/browser",headless=True,args=["--no-sandbox","--disable-dev-shm-usage"])
    for width,height in [(320,640),(390,844),(741,800),(840,800),(1024,800)]:
        page = browser.new_page(viewport={"width":width,"height":height},device_scale_factor=1)
        errors=[]; requests=[]
        page.on("pageerror",lambda err: errors.append(str(err)))
        page.on("request",lambda req: requests.append(req.url))
        page.add_init_script(fixture)
        page.goto(path.as_uri())
        assert page.locator("nav button").count()==5
        assert page.locator("nav").get_by_text("World Clock",exact=True).is_visible()
        nav_rects=page.locator("nav button").evaluate_all("(xs)=>xs.map(x=>x.getBoundingClientRect().toJSON())")
        assert all(r["x"]>=0 and r["right"]<=width+0.5 for r in nav_rects),nav_rects
        assert all(r["height"]>=44 for r in nav_rects),nav_rects
        page.locator("nav").get_by_text("World Clock",exact=True).click()
        assert page.get_by_text("Local time",exact=True).is_visible()
        page.get_by_role("button",name="Add city").click()
        page.get_by_role("searchbox").fill("abu dhabi")
        page.get_by_role("button",name="Abu Dhabi Asia/Dubai").click()
        page.get_by_role("button",name="Add city").click()
        page.get_by_role("searchbox").fill("Tokyo")
        page.get_by_role("button",name="Tokyo Asia/Tokyo").click()
        assert page.locator("#worldRows .worldCity").all_text_contents()==["Abu Dhabi","Tokyo"]
        assert "Tomorrow" in page.locator("#worldRows").inner_text()
        page.get_by_role("button",name="Move Tokyo up").click()
        assert page.locator("#worldRows .worldCity").all_text_contents()==["Tokyo","Abu Dhabi"]
        page.get_by_role("button",name="Rename Tokyo").click()
        page.locator("#worldRenameInput").fill("Tokyo home")
        page.get_by_role("button",name="Save name").click()
        assert page.locator("#worldRows .worldCity").all_text_contents()==["Tokyo home","Abu Dhabi"]
        page.reload()
        page.locator("nav").get_by_text("World Clock",exact=True).click()
        assert page.locator("#worldRows .worldCity").all_text_contents()==["Tokyo home","Abu Dhabi"]
        page.get_by_role("button",name="Remove Tokyo home").click()
        assert page.locator("#worldRows .worldCity").all_text_contents()==["Abu Dhabi"]
        page.get_by_role("button",name="Add city").click()
        page.get_by_role("searchbox").fill("Sharjah")
        page.get_by_role("button",name="Sharjah AE · Asia/Dubai").click()
        assert page.locator("#worldRows .worldCity").all_text_contents()==["Abu Dhabi","Sharjah"]
        # Settings uses page 4; return to World Clock index 5.
        page.get_by_role("button",name="Settings",exact=True).click()
        assert page.get_by_role("heading",name="Settings").is_visible()
        page.get_by_role("button",name="Done",exact=True).click()
        assert page.get_by_role("heading",name="World Clock").is_visible()
        for old in ["Alarms","Timer","Stopwatch","Challenges"]:
            page.locator("nav").get_by_text(old,exact=True).click()
            assert page.locator("nav button.active").inner_text()==old
        assert not errors,errors
        assert not [r for r in requests if r.startswith(("http:","https:"))],requests
        print(f"{width}x{height}: five tabs, responsive bounds, add/search/reorder/rename/reload/remove, old tabs, settings, no HTTP requests: PASS")
        page.close()
    browser.close()
