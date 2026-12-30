// Native WebGL bridge used by the worker and by the main-thread fallback.
// Its only input is one same-origin bundle and an anonymous view description.
(() => {
    'use strict';

    function batch(gl, vertex, pixel) {
        const program = gl.createProgram();
        for (const [stage, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, pixel]]) {
            const shader = gl.createShader(stage);
            gl.shaderSource(shader, source);
            gl.compileShader(shader);
            if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
                throw new Error(gl.getShaderInfoLog(shader));
            }
            gl.attachShader(program, shader);
            gl.deleteShader(shader);
        }
        gl.linkProgram(program);
        if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
            throw new Error(gl.getProgramInfoLog(program));
        }
        return {
            program,
            camera: gl.getUniformLocation(program, 'camera'),
            clock: gl.getUniformLocation(program, 'clock'),
            spine: gl.getUniformLocation(program, 'spine[0]'),
        };
    }

    function graphics(canvas, onLoss, onRestored) {
        const gl = canvas.getContext('webgl2', {
            depth: true, alpha: false, antialias: false, preserveDrawingBuffer: false,
            powerPreference: 'high-performance',
        });
        if (!gl) throw new Error('WebGL 2 is unavailable');
        canvas.addEventListener('webglcontextlost', onLoss);
        canvas.addEventListener('webglcontextrestored', onRestored);
        const limit = Math.min(gl.getParameter(gl.MAX_TEXTURE_SIZE), gl.getParameter(gl.MAX_RENDERBUFFER_SIZE));
        const [maxWidth, maxHeight] = gl.getParameter(gl.MAX_VIEWPORT_DIMS);
        const vao = gl.createVertexArray();
        const mesh = gl.createBuffer(), triangles = gl.createBuffer();
        const target = gl.createFramebuffer();
        const depth = gl.createRenderbuffer();
        const color = gl.createTexture();
        const pixels = gl.createBuffer();
        let previous, sampleWidth = 0;
        const still = gl.createFramebuffer();
        const stillDepth = gl.createRenderbuffer(), stillColor = gl.createRenderbuffer();
        let fixed = 0, redraw = true, pending;
        const main = typeof document !== 'undefined';
        const yieldFrame = () => new Promise(resolve => requestAnimationFrame(resolve));
        const shaders = [], bindings = [], decoder = new TextDecoder();
        const camera = new Float32Array(4), clock = new Float32Array(4);
        let memory, split, count, bones, api;
        let width = 0, height = 0;
        const floats = (ptr, size) => new Float32Array(memory.buffer, ptr, size);

        function prepare(w, h) {
            if (w === width && h === height) return;
            width = canvas.width = w;
            height = canvas.height = h;
            gl.viewport(0, 0, width, height);
            gl.bindFramebuffer(gl.FRAMEBUFFER, target);
            gl.bindTexture(gl.TEXTURE_2D, color);
            gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, width, height, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
            // The bloom composite samples levels 0, 3 and 5. Stop the chain
            // at the last level it can read, including after a viewport resize.
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAX_LEVEL, 5);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
            gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, color, 0);
            gl.bindRenderbuffer(gl.RENDERBUFFER, depth);
            gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, width, height);
            gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, depth);
            if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
                throw new Error('Incomplete scene target');
            }
            gl.bindFramebuffer(gl.FRAMEBUFFER, still);
            gl.bindRenderbuffer(gl.RENDERBUFFER, stillDepth);
            gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, width, height);
            gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, stillDepth);
            gl.bindRenderbuffer(gl.RENDERBUFFER, stillColor);
            gl.renderbufferStorage(gl.RENDERBUFFER, gl.RGBA8, width, height);
            gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.RENDERBUFFER, stillColor);
            if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
                throw new Error('Incomplete background target');
            }
            redraw = true;
        }

        function use(slot) {
            const item = bindings[slot];
            gl.useProgram(item.program);
            gl.uniform4fv(item.camera, camera);
            gl.uniform4fv(item.clock, clock);
            if (item.spine && bones) gl.uniform3fv(item.spine, bones);
        }

        const scene = {
            shader(id, ptr, length) {
                shaders[id] = decoder.decode(new Uint8Array(memory.buffer, ptr, length));
            },
            upload(vertices, size, ptr, length, fixedCount) {
                fixed = fixedCount;
                count = length;
                gl.bindVertexArray(vao);
                gl.bindBuffer(gl.ARRAY_BUFFER, mesh);
                gl.bufferData(gl.ARRAY_BUFFER, floats(vertices, size * 14), gl.STATIC_DRAW);
                let offset = 0;
                [3, 3, 3, 1, 2, 1, 1].forEach((components, slot) => {
                    gl.vertexAttribPointer(slot, components, gl.FLOAT, false, 56, offset);
                    gl.enableVertexAttribArray(slot);
                    offset += components * 4;
                });
                gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, triangles);
                gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint32Array(memory.buffer, ptr, length), gl.STATIC_DRAW);
                gl.bindVertexArray(null);
            },
            camera(magnification, x, y, yaw, event, time, lunar) {
                if (camera[1] !== Math.fround(x) || camera[2] !== Math.fround(y) || clock[3] !== Math.fround(yaw)) redraw = true;
                camera[0] = magnification;
                camera[1] = x;
                camera[2] = y;
                camera[3] = width / height;
                clock[0] = time;
                clock[1] = event;
                clock[2] = lunar;
                clock[3] = yaw;
            },
            pose(ptr, size) {
                bones = floats(ptr, size * 3);
            },
            pass(id, start, length) {
                if (id === 0) {
                    if (!redraw) return;
                    gl.bindFramebuffer(gl.FRAMEBUFFER, still);
                    gl.bindTexture(gl.TEXTURE_2D, null);
                    gl.clear(gl.DEPTH_BUFFER_BIT);
                    use(0);
                    gl.drawArrays(gl.TRIANGLES, 0, 3);
                } else if (id === 1) {
                    use(1);
                    gl.bindVertexArray(vao);
                    gl.enable(gl.DEPTH_TEST);
                    if (redraw) {
                        gl.drawElements(gl.TRIANGLES, fixed, gl.UNSIGNED_INT, 0);
                        redraw = false;
                    }
                    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, still);
                    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, target);
                    gl.blitFramebuffer(0, 0, width, height, 0, 0, width, height,
                        gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT, gl.NEAREST);
                    gl.drawElements(gl.TRIANGLES, length - fixed, gl.UNSIGNED_INT, fixed * 4);
                } else if (id === 2) {
                    gl.depthMask(false);
                    gl.enable(gl.BLEND);
                    // Lights contribute radiance with zero alpha. Soft contact
                    // shadows attenuate the background with premultiplied alpha.
                    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
                    gl.drawElements(gl.TRIANGLES, count - start, gl.UNSIGNED_INT, start * 4);
                    gl.depthMask(true);
                    gl.disable(gl.BLEND);
                    gl.disable(gl.DEPTH_TEST);
                    gl.bindVertexArray(null);
                } else {
                    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
                    gl.bindTexture(gl.TEXTURE_2D, color);
                    gl.generateMipmap(gl.TEXTURE_2D);
                    use(2);
                    gl.drawArrays(gl.TRIANGLES, 0, 3);
                }
            },
        };

        return {
            scene,
            async install(instance, signal) {
                api = instance.exports;
                memory = api.memory;
                split = api.init();
                for (const [vertex, fragment] of [[2, 3], [0, 1], [2, 4]]) {
                    if (main) await yieldFrame();
                    signal.throwIfAborted();
                    bindings.push(batch(gl, shaders[vertex], shaders[fragment]));
                }
            },
            ready() {
                if (gl.isContextLost()) throw new Error('Lost rendering context');
                if (pending) {
                    const status = gl.clientWaitSync(pending, 0, 0);
                    if (status === gl.TIMEOUT_EXPIRED) return false;
                    gl.deleteSync(pending);
                    pending = null;
                    if (status === gl.WAIT_FAILED) throw new Error('GPU fence failed');
                }
                return true;
            },
            draw(time, view, measure) {
                const scale = Math.min(view.dpr,
                    Math.min(limit, maxWidth) / view.width, Math.min(limit, maxHeight) / view.height);
                prepare(Math.max(1, Math.round(view.width * scale)), Math.max(1, Math.round(view.height * scale)));
                api.frame(time, width / height, view.dinner, split, view.stacked);
                if (measure) {
                    // Read one scanline through the animated subject, after the
                    // final shader pass. Never sample the document or its forms.
                    if (gl.drawingBufferWidth !== width || gl.drawingBufferHeight !== height) {
                        throw new Error('Invalid drawing buffer');
                    }
                    const row = Math.floor(height * (1 + camera[2]) / 2);
                    sampleWidth = width;
                    gl.bindBuffer(gl.PIXEL_PACK_BUFFER, pixels);
                    gl.bufferData(gl.PIXEL_PACK_BUFFER, width * 4, gl.STREAM_READ);
                    gl.readPixels(0, row, width, 1, gl.RGBA, gl.UNSIGNED_BYTE, 0);
                    gl.bindBuffer(gl.PIXEL_PACK_BUFFER, null);
                }
                // Never block input on a readback or queue main-thread work
                // ahead of a slow GPU. Poll the fence on the next display tick.
                if (main || measure) {
                    pending = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0);
                    if (!pending) throw new Error('GPU fence unavailable');
                    gl.flush();
                }
            },
            changed() {
                const line = new Uint8Array(sampleWidth * 4);
                gl.bindBuffer(gl.PIXEL_PACK_BUFFER, pixels);
                gl.getBufferSubData(gl.PIXEL_PACK_BUFFER, 0, line);
                gl.bindBuffer(gl.PIXEL_PACK_BUFFER, null);
                if (gl.getError() !== gl.NO_ERROR || !line.some((v, i) => i % 4 !== 3 && v)) {
                    throw new Error('Missing scene pixels');
                }
                const changed = !previous || previous.length !== line.length || line.some((v, i) => v !== previous[i]);
                previous = line;
                return changed;
            },
            stats() {
                return { width, height, time: clock[0], triangles: count / 3, memory: memory.buffer.byteLength };
            },
            dispose() {
                canvas.removeEventListener('webglcontextlost', onLoss);
                canvas.removeEventListener('webglcontextrestored', onRestored);
                if (gl.isContextLost()) return;
                gl.useProgram(null);
                if (pending) gl.deleteSync(pending);
                gl.deleteVertexArray(vao);
                gl.deleteBuffer(mesh);
                gl.deleteBuffer(triangles);
                gl.deleteBuffer(pixels);
                gl.deleteTexture(color);
                gl.deleteRenderbuffer(depth);
                gl.deleteFramebuffer(target);
                gl.deleteFramebuffer(still);
                gl.deleteRenderbuffer(stillColor);
                gl.deleteRenderbuffer(stillDepth);
                for (const {program} of bindings) gl.deleteProgram(program);
                gl.getExtension('WEBGL_lose_context')?.loseContext();
            },
        };
    }

    async function render(canvas, url, view, report, signal) {
        let lost = false, disposed = false, frame = 0, elapsed = view.time || 0, lastTime = 0;
        let total = 0, sample = 0, checkpoint, immediate = 2;
        function lose(event) {
            event.preventDefault();
            lost = true;
            report({ type: 'lost-context' });
        }
        // Restoration invalidates every old GL handle. Remount under the live
        // portal's authority so a late event cannot revive a discarded theme.
        const pipeline = graphics(canvas, lose, () => report({ type: 'restored' }));
        function dispose() {
            if (disposed) return;
            disposed = true;
            cancelAnimationFrame(frame);
            pipeline.dispose();
        }
        signal.addEventListener('abort', dispose, { once: true });
        try {
            const response = await fetch(url, {
                mode: 'same-origin', credentials: 'omit', redirect: 'error', integrity: view.integrity || '', signal,
            });
            if (!response.ok || response.headers.get('content-type')?.split(';')[0] !== 'application/wasm') {
                throw new Error('Missing WebAssembly package');
            }
            const imports = { scene: pipeline.scene };
            const compiled = WebAssembly.instantiateStreaming ?
                await WebAssembly.instantiateStreaming(response, imports) :
                await WebAssembly.instantiate(await response.arrayBuffer(), imports);
            signal.throwIfAborted();
            await pipeline.install(compiled.instance, signal);
        } catch (error) {
            dispose();
            throw error;
        }

        function tick(now) {
            frame = 0;
            if (lost || disposed || signal.aborted || view.suspended) return;
            if (view.validUntil !== undefined && Date.now() >= view.validUntil) {
                report({type:'expired', validUntil:view.validUntil});
                return;
            }
            try {
                if (!pipeline.ready()) {
                    frame = requestAnimationFrame(tick);
                    return;
                }
                if (checkpoint) {
                    if (pipeline.changed()) report(checkpoint);
                    checkpoint = null;
                    if (disposed || signal.aborted) return;
                }
                // Use the next display opportunity without imposing a frame cap.
                const diff = lastTime ? now - lastTime : 0;
                lastTime = now;
                if (!view.paused) elapsed = (elapsed + Math.min(diff, 350) * .001) % 180;
                const measure = !view.paused && (immediate > 0 || sample >= 89 || now - started >= 1000);
                pipeline.draw(elapsed, view, measure);
                total++;
                sample++;
                if (measure || view.paused) {
                    const info = {
                        type: 'frame', ...pipeline.stats(), frames: total, average: (now - started) / sample,
                        generation: view.generation,
                    };
                    // A deliberate single-frame export must be captured in
                    // this task before the default framebuffer is discarded.
                    if (view.paused) report(info);
                    else checkpoint = info;
                    if (immediate) immediate--;
                    started = now;
                    sample = 0;
                }
            } catch {
                report({ type: 'loss' });
                return;
            }
            if (!view.paused && !disposed) frame = requestAnimationFrame(tick);
        }
        let started = performance.now();
        function update(next) {
            const wasStopped = view.paused || view.suspended;
            const resized = view.width !== next.width || view.height !== next.height || view.dpr !== next.dpr ||
                view.generation !== next.generation;
            view = next;
            if (resized || wasStopped || view.suspended || view.paused) {
                immediate = 2;
                checkpoint = null;
                lastTime = 0;
                sample = 0;
                started = performance.now();
            }
            if (view.suspended || (view.paused && total && !resized)) {
                cancelAnimationFrame(frame);
                frame = 0;
            } else if (!disposed && !frame) frame = requestAnimationFrame(tick);
        }
        update(view);
        return { update, dispose };
    }

    // A late main-thread download belongs to the requesting script element.
    // Direct capture tools and the worker use the standalone bridge.
    const tag = typeof document === 'undefined' ? null : document.currentScript;
    if (tag?.hasAttribute('data-festival-bridge')) tag.festivalRenderer = render;
    else globalThis.festivalRenderer = render;
})();
