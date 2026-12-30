"""Real Chromium lyric layout, gesture and karaoke checks for the private TLS fixture."""
from pathlib import Path
import stat
from urllib.parse import urlencode

from media_browser_helpers import wait_for_target

LONG_TEXT = '这句歌词超过屏幕宽度需要自动换行而不能截掉文字顶部和底部' * 3


def regular(path, root, maximum):
    if not path.is_absolute() or not path.is_relative_to(root):
        raise ValueError('absolute owned fixture file required')
    for parent in (path, *path.parents):
        if parent.is_symlink():
            raise ValueError('fixture symlink refused')
        if parent == root:
            break
    info = path.stat()
    if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= maximum:
        raise ValueError('bounded regular fixture file required')
    return path.read_bytes()


def lyric_geometry(page, selector):
    return page.locator(selector).evaluate('''line=>{
        line.style.whiteSpace='nowrap';const before=getComputedStyle(line).fontSize;line.style.removeProperty('white-space');
        const style=getComputedStyle(line),box=line.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(line);
        const rows=[...range.getClientRects()],panel=line.closest('.sync-lyrics-lines,.fullscreen-lyrics-column,#lyrics'),clip=panel?.getBoundingClientRect();
        return {before,after:style.fontSize,textLength:line.textContent.length,whiteSpace:style.whiteSpace,rows:rows.length,
            glyphsInside:rows.every(row=>row.top>=box.top-1&&row.bottom<=box.bottom+1),
            glyphsInsidePanel:!clip||rows.every(row=>row.top>=clip.top-1&&row.bottom<=clip.bottom+1),
            scrollWidth:line.scrollWidth,clientWidth:line.clientWidth,scrollHeight:line.scrollHeight,clientHeight:line.clientHeight};}''')


def check_geometry(value, require_visible=True):
    assert value['before'] == value['after'] and value['whiteSpace'] == 'normal' and value['rows'] > 1 and value['glyphsInside']
    if require_visible:
        assert value['glyphsInsidePanel']
    assert value['scrollWidth'] <= value['clientWidth'] + 1 and value['scrollHeight'] <= value['clientHeight'] + 1


def lyric_viewport(page, selector):
    return page.locator(selector).evaluate('''line=>{
        const panel=line.closest('.sync-lyrics-lines,.fullscreen-lyrics-column,#lyrics');
        if(!panel)throw Error('actual lyric viewport required');
        const range=document.createRange();range.selectNodeContents(line);const glyphs=[...range.getClientRects()];
        const box=panel.getBoundingClientRect(),style=getComputedStyle(panel);
        return {glyphTop:Math.min(...glyphs.map(r=>r.top)),glyphBottom:Math.max(...glyphs.map(r=>r.bottom)),
            top:box.top+panel.clientTop,bottom:box.top+panel.clientTop+panel.clientHeight,
            height:panel.clientHeight,scrollHeight:panel.scrollHeight,scrollTop:panel.scrollTop,
            x:box.left+box.width/4,overflowY:style.overflowY,pointerEvents:style.pointerEvents,
            fontSize:getComputedStyle(line).fontSize,textLength:line.textContent.length};
    }''')


def native_lyric_scroll(page, selector, edge, mechanism):
    cdp = page.context.new_cdp_session(page) if mechanism == 'touch' else None
    count = 0
    try:
        for _ in range(12):
            state = lyric_viewport(page, selector)
            if edge == 'start':
                reached = state['glyphTop'] >= state['top']-1 and state['glyphTop'] < state['bottom']-1
                delta = state['glyphTop']-state['top']-6
            else:
                reached = state['glyphBottom'] <= state['bottom']+1 and state['glyphBottom'] > state['top']+1
                delta = state['glyphBottom']-state['bottom']+6
            if reached:
                return {**state, 'native_input_count': count}
            assert state['overflowY'] in ('auto', 'scroll') and state['pointerEvents'] != 'none'
            if mechanism == 'wheel':
                page.mouse.move(state['x'], (state['top']+state['bottom'])/2)
                page.mouse.wheel(0, delta)
            else:
                distance = min(max(abs(delta), 24), state['height']*.55)
                direction = 1 if delta > 0 else -1
                start = state['top']+state['height']*(.8 if direction > 0 else .2)
                assert page.locator(selector).evaluate('''(line,point)=>line.closest('.sync-lyrics-lines,.fullscreen-lyrics-column,#lyrics')
                    .contains(document.elementFromPoint(point.x,point.y))''', {'x': state['x'], 'y': start}), 'touch must start on lyrics, outside playback controls'
                cdp.send('Input.dispatchTouchEvent', {'type': 'touchStart', 'touchPoints': [{'x': state['x'], 'y': start}]})
                for step in range(1, 13):
                    point = {'x': state['x'], 'y': start-direction*distance*step/12}
                    cdp.send('Input.dispatchTouchEvent', {'type': 'touchMove', 'touchPoints': [point]})
                    page.wait_for_timeout(24)
                # A real finger pause before release avoids an uncontrolled fling.
                page.wait_for_timeout(100)
                cdp.send('Input.dispatchTouchEvent', {'type': 'touchEnd', 'touchPoints': []})
            count += 1
            page.wait_for_timeout(120)
        raise AssertionError('lyric edge not reachable using actual '+mechanism)
    finally:
        if cdp is not None:
            cdp.detach()


def check_native_scroll_evidence(value, inputs):
    check_geometry(value, require_visible=False)
    assert len(inputs) == 2 and {row['mechanism'] for row in inputs} == {'wheel', 'touch'}
    for row in inputs:
        start, end = row['start'], row['end']
        assert all(type(v['native_input_count']) is int and v['native_input_count'] > 0 for v in (start, end)), (
            row['mechanism'], [(v['native_input_count'], v.get('scrollTop'), v.get('height'), v['glyphTop'], v['glyphBottom'])
                               for v in (start, end)])
        assert start['fontSize'] == end['fontSize'] == value['after']
        assert start['textLength'] == end['textLength'] == value['textLength']
        assert start['glyphTop'] >= start['top']-1 and start['glyphTop'] < start['bottom']-1
        assert end['glyphBottom'] <= end['bottom']+1 and end['glyphBottom'] > end['top']+1


def verify_lyric_access(page, selector, preserve_playback=False):
    value, viewport = lyric_geometry(page, selector), lyric_viewport(page, selector)
    tall = viewport['glyphBottom']-viewport['glyphTop'] > viewport['height']
    check_geometry(value, require_visible=not tall)
    if not tall:
        return {'geometry': value, 'viewport': viewport, 'all_glyphs_visible': True}
    before = page.evaluate('()=>({index:currentIndex,time:art.currentTime,paused:art.video.paused})') if preserve_playback else None
    inputs = []
    # A resize can leave the last line visible. Start at the first line so
    # reaching each recorded edge requires genuine wheel or touch input.
    native_lyric_scroll(page, selector, 'start', 'wheel')
    for mechanism in ('wheel', 'touch'):
        end = native_lyric_scroll(page, selector, 'end', mechanism)
        start = native_lyric_scroll(page, selector, 'start', mechanism)
        inputs.append({'mechanism': mechanism, 'start': start, 'end': end})
    check_native_scroll_evidence(value, inputs)
    if before is not None:
        viewport_node = page.locator(selector).locator('xpath=..')
        assert viewport_node.get_attribute('id') == 'inlineLyricsTrack'
        viewport_node.locator('xpath=..').focus()
        scroll_before = lyric_viewport(page, selector)['scrollTop']
        page.keyboard.press('PageDown')
        page.wait_for_function('(before)=>document.getElementById("inlineLyricsLines").scrollTop>before+1', arg=scroll_before)
        after = page.evaluate('()=>({index:currentIndex,time:art.currentTime,paused:art.video.paused})')
        assert before['index'] == after['index'] and before['paused'] and after['paused']
        assert abs(before['time']-after['time']) < .05, 'vertical lyric input must not seek'
    return {'geometry': value, 'viewport': viewport, 'all_glyphs_visible_at_once': False,
            'complete_text_accessible_by_actual_input': inputs, 'keyboard_scroll_preserved_playback': before is not None}


def verify_center_play(page):
    inputs = []
    for text in ('短句', LONG_TEXT):
        for mechanism in ('mouse', 'touch'):
            page.evaluate('''text=>{art.pause();const base=art.currentTime;
                activeLyricEntries=Array.from({length:7},(_,i)=>({time:i<=3?0:base+(i-3)*60,text:i===3?text:'短句'}));
                document.getElementById('inlineLyrics').classList.remove('hidden');renderLyricWindow(3);}''', text)
            page.wait_for_function('()=>art.video.paused && !art.video.seeking && !art.maskElement.hidden')
            before = page.evaluate('''()=>{const button=art.maskElement,box=button.getBoundingClientRect();
                const x=box.left+box.width/2,y=box.top+box.height/2;
                return {x,y,buttonHit:document.elementFromPoint(x,y)?.closest('.art-center-play')===button,
                    index:currentIndex,sequence:playerSwitchSequence,source:art.video.currentSrc,time:art.currentTime,
                    lyricLength:document.querySelector('#inlineLyricsTrack .sync-lyric.current').textContent.length};}''')
            assert before['buttonHit'] and before['lyricLength'] == len(text)
            state = page.evaluate_handle('''()=>{const state={video:art.video,seeks:0};
                state.onSeek=()=>state.seeks++;state.video.addEventListener('seeking',state.onSeek);return state;}''')
            try:
                if mechanism == 'mouse':
                    page.mouse.click(before['x'], before['y'])
                else:
                    page.touchscreen.tap(before['x'], before['y'])
                page.wait_for_function('(before)=>!art.video.paused && art.currentTime>before+.05', arg=before['time'], timeout=30000)
                # Observe beyond the background gesture's 250ms next-track timer.
                page.wait_for_timeout(400)
                after = page.evaluate('''state=>({index:currentIndex,sequence:playerSwitchSequence,
                    source:art.video.currentSrc,time:art.currentTime,paused:art.video.paused,pending:clickTimer!==null,
                    sameVideo:state.video===art.video,seeks:state.seeks})''', state)
            finally:
                page.evaluate("state=>state.video.removeEventListener('seeking',state.onSeek)", state)
                state.dispose()
            assert not after['paused'] and not after['pending']
            assert (before['index'], before['sequence'], before['source']) == (after['index'], after['sequence'], after['source'])
            assert after['sameVideo'] and after['seeks'] == 0 and before['time'] < after['time'], 'center play must resume without seeking'
            inputs.append({'mechanism': mechanism, 'before': before, 'after': after})
    page.evaluate('()=>art.pause()')
    return inputs


def verify_lyric_gestures(page):
    page.evaluate('()=>selectMedia(0)')
    page.wait_for_function('() => currentIndex===0 && art.currentTime>.1 && !art.video.paused', timeout=30000)
    point = page.locator('#inlineLyricsLines').evaluate('node=>{const r=node.getBoundingClientRect();return {x:r.left+r.width*.55,y:r.top+r.height*.35};}')
    page.mouse.click(point['x'], point['y'])
    page.wait_for_function('() => currentIndex===1 && art.currentTime>.1 && !art.video.paused', timeout=30000)
    page.mouse.dblclick(point['x'], point['y'], delay=80)
    page.wait_for_function('() => currentIndex===0 && art.currentTime>.1 && !art.video.paused', timeout=30000)
    page.evaluate('()=>art.pause()')
    before = page.evaluate('()=>art.currentTime')
    page.mouse.move(point['x']-45, point['y']);page.mouse.down()
    page.mouse.move(point['x']+45, point['y'], steps=12);page.mouse.up()
    page.wait_for_function('(before)=>currentIndex===0 && art.video.paused && art.currentTime>=before+15 && art.currentTime<=before+22', arg=before, timeout=30000)
    return {'single_click_next': True, 'double_click_previous': True, 'horizontal_drag_seeks_without_track_change': True,
            'horizontal_delta_seconds': page.evaluate('()=>art.currentTime')-before}


def exercise_lyrics_and_karaoke(browser, base, folder, karaoke_id, record, cookies):
    if base != 'https://business.fixture.test' or not __debug__:
        raise ValueError('Private TLS fixture and Python assertions required')
    context = browser.new_context(viewport={'width': 390, 'height': 844}, has_touch=True)
    context.add_cookies(cookies)
    page = context.new_page()
    geometry = []
    try:
        page.goto(base + '/api/v1/media/music/category?' + urlencode({'path': folder}), wait_until='domcontentloaded')
        wait_for_target(page, '() => typeof art!=="undefined" && art && typeof FrontierLyricsUI!=="undefined"', timeout=45000)
        page.wait_for_function('() => art.currentTime>.1 && !art.video.seeking && art.video.readyState>=2 && inlineLyricsRequest===null', timeout=30000)
        page.evaluate('()=>art.pause()')
        page.wait_for_function('() => art.video.paused')
        for width, height in ((390, 844), (768, 1024), (1360, 768)):
            page.set_viewport_size({'width': width, 'height': height})
            # Layout-only fixture data passes through the actual served shared
            # renderer. No response, asset or player implementation is replaced.
            page.evaluate('''text=>{const base=art.currentTime;activeLyricEntries=Array.from({length:11},(_,i)=>({time:i<=3?0:base+i-3,text:i===3?text:'短句 '+i}));
                document.getElementById('inlineLyrics').classList.remove('hidden');renderLyricWindow(3);}''', LONG_TEXT)
            page.wait_for_function('() => (document.getElementById("inlineLyricsTrack").children.length===7)')
            page.wait_for_function('(text)=>activeLyricIndex===3 && document.querySelector("#inlineLyricsTrack .sync-lyric.current").textContent===text', arg=LONG_TEXT)
            inline = verify_lyric_access(page, '#inlineLyricsTrack .sync-lyric.current', preserve_playback=True)
            wrapped = page.evaluate('''()=>{const track=document.getElementById('inlineLyricsTrack');
                animateLyricForward(4);return {stationary:new DOMMatrixReadOnly(getComputedStyle(track).transform).isIdentity,
                    rows:track.children.length,active:activeLyricIndex};}''')
            assert wrapped == {'stationary': True, 'rows': 7, 'active': 4}
            page.evaluate('()=>{activeLyricEntries.forEach(entry=>entry.text="短句");renderLyricWindow(3);}')
            animation = page.evaluate('''()=>{const track=document.getElementById('inlineLyricsTrack'),height=track.firstElementChild.offsetHeight;
                animateLyricForward(4);return {height,transform:track.style.transform,rows:track.children.length};}''')
            assert animation['height'] > 0 and animation['transform'] == f"translateY(-{animation['height']}px)" and animation['rows'] == 8
            page.wait_for_function('() => (document.getElementById("inlineLyricsTrack").children.length===7)')
            page.evaluate('''text=>{activeLyricEntries[3].text=text;renderLyricWindow(3);}''', LONG_TEXT)
            # Use the same single render as the user. Its scheduled layout can
            # still reposition the column before the first native gesture.
            page.evaluate('''async () => {
                openFullscreenLyrics();
                const row = document.querySelector('.fullscreen-lyric-line[data-lyric-index="3"]');
                const frame = () => new Promise(resolve => requestAnimationFrame(resolve));
                await document.fonts.ready;
                await frame();
                await Promise.all(row.getAnimations().map(animation => animation.finished));
                await frame();
            }''')
            full = verify_lyric_access(page, '.fullscreen-lyric-line[data-lyric-index="3"]')
            assert page.locator('.fullscreen-lyrics-column').count() == 3
            page.screenshot(path=str(Path(record['output']) / f'lyrics-{width}.png'))
            page.evaluate('()=>closeFullscreenLyrics()')
            center_play = verify_center_play(page)
            geometry.append({'viewport': [width, height], 'inline': inline, 'fullscreen': full,
                             'row_offset': animation, 'wrapped_direct_render': wrapped,
                             'center_play_inputs': center_play})
        gestures = verify_lyric_gestures(page)
        record['shared_lyrics'] = {'actual_served_renderer': True, 'layout_fixture_not_lyric_relation': True, 'layouts': geometry, 'gestures': gestures}
        record['shared_lyrics_verified'] = True
    finally:
        context.close()
    context = browser.new_context(viewport={'width': 1360, 'height': 900})
    context.add_cookies(cookies)
    context.add_init_script('''window.nativeKaraoke={context200:false,account200:false,accountStatus:0,prematureEnable:false,microphoneCalls:0};
        const savedFetch=window.fetch.bind(window);window.fetch=(...args)=>{const result=savedFetch(...args);result.then(response=>{
            const path=new URL(response.url).pathname;if(path==='/api/v1/karaoke/context')nativeKaraoke.context200=response.status===200;
            if(path==='/api/v1/karaoke/account/profile'){nativeKaraoke.account200=response.status===200;
                nativeKaraoke.accountStatus=response.status;}},()=>{});return result;};
        const media=navigator.mediaDevices;if(media?.getUserMedia){const original=media.getUserMedia.bind(media);
            media.getUserMedia=(...args)=>{nativeKaraoke.microphoneCalls++;return original(...args);};}
        new MutationObserver(()=>{const button=document.getElementById('record');if(button&&!button.disabled&&
            !nativeKaraoke.context200)nativeKaraoke.prematureEnable=true;
        }).observe(document,{subtree:true,childList:true,attributes:true,attributeFilter:['disabled']});''')
    page = context.new_page()
    try:
        page.goto(base + '/karaoke/?' + urlencode({'media': karaoke_id}), wait_until='domcontentloaded')
        wait_for_target(page, """() => typeof state!=="undefined" && state.ready &&
            document.querySelector("#lyrics.frontier-karaoke-lyrics") && nativeKaraoke.account200 &&
            !document.getElementById("record").disabled && state.lyrics.length""", timeout=30000)
        actual = page.evaluate('({...nativeKaraoke,ready:state.ready,shared:!!window.FrontierLyricsUI,rows:document.querySelector("#lyrics").children.length,phase:state.phase})')
        assert actual['context200'] and actual['account200'] and not actual['prematureEnable'] and actual['microphoneCalls'] == 0
        assert actual['ready'] and actual['shared'] and actual['rows'] == 7 and actual['phase'] == 'idle'
        page.evaluate('''text=>{state.lyrics=Array.from({length:7},(_,i)=>({time:Math.max(0,i-3),text:i===3?text:'短句'}));
            state.activeLyric=3;renderLyricContainer(elements.lyrics,3);}''', LONG_TEXT[:40])
        karaoke_geometry = lyric_geometry(page, '#lyrics .sync-lyric.current')
        check_geometry(karaoke_geometry)
        page.locator('#fullLyrics').click()
        assert page.locator('#lyricsOverlay .fullscreen-lyrics-column').count() == 3
        page.screenshot(path=str(Path(record['output']) / 'karaoke-ready.png'))
        def account_failure(route):
            route.fulfill(status=503, content_type='application/json', body='{"detail":"Account unavailable in fault injection"}')
        context.route('**/api/v1/karaoke/account/profile', account_failure)
        # The public session remains valid. Only the optional recording
        # profile fails, so local capture stays usable and upload is disabled.
        assert context.request.get(base + '/api/v1/karaoke/account/status').json()['authenticated']
        degraded = context.new_page()
        degraded.goto(base + '/karaoke/?' + urlencode({'media': karaoke_id}), wait_until='domcontentloaded')
        wait_for_target(degraded, '() => (typeof state!=="undefined" && state.ready && nativeKaraoke.accountStatus===503 && !elements.record.disabled)', timeout=30000)
        fallback = degraded.evaluate('''({...nativeKaraoke,ready:state.ready,disabled:elements.record.disabled,
            profileUnavailable:state.account===null,uploadDisabled:elements.upload.disabled})''')
        assert fallback['context200'] and not fallback['account200'] and not fallback['prematureEnable']
        assert fallback['ready'] and not fallback['disabled'] and fallback['profileUnavailable'] and fallback['uploadDisabled']
        assert fallback['microphoneCalls'] == 0
        degraded.close()
        context.unroute('**/api/v1/karaoke/account/profile', account_failure)
        failed = context.new_page()
        failed.goto(base + '/karaoke/', wait_until='domcontentloaded')
        wait_for_target(failed, '() => (typeof state!=="undefined" && document.getElementById("status").textContent.includes("初始化失败"))', timeout=30000)
        refused = failed.evaluate('''async()=>{await startRecording();return {ready:state.ready,disabled:elements.record.disabled,
            phase:state.phase,microphoneCalls:nativeKaraoke.microphoneCalls};}''')
        assert refused == {'ready': False, 'disabled': True, 'phase': 'idle', 'microphoneCalls': 0}
        failed.close()
        record['karaoke'] = {'valid': actual, 'invalid_media_refused': refused, 'lyrics': karaoke_geometry,
                             'profile_503': fallback, 'account_fault_injection': True,
                             'microphone_or_recording_tested': False, 'response_observation_only': True}
        record['karaoke_readiness_verified'] = True
    finally:
        context.close()
