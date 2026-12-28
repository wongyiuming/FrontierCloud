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
            detail: gl.getUniformLocation(program, 'detail'),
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
        const widthLimit = Math.min(gl.getParameter(gl.MAX_TEXTURE_SIZE), gl.getParameter(gl.MAX_RENDERBUFFER_SIZE));
        const vao = gl.createVertexArray();
        const mesh = gl.createBuffer(), triangles = gl.createBuffer();
        const target = gl.createFramebuffer();
        const depth = gl.createRenderbuffer();
        const color = gl.createTexture();
        const still = gl.createFramebuffer();
        const stillDepth = gl.createRenderbuffer(), stillColor = gl.createRenderbuffer();
        let fixed = 0, redraw = true, pending;
        const main = typeof document !== 'undefined';
        const yieldFrame = () => new Promise(resolve => requestAnimationFrame(resolve));
        const shaders = [], bindings = [], decoder = new TextDecoder();
        const camera = new Float32Array(4), clock = new Float32Array(4);
        let memory, split, count, scale, bones, api;
        let width = 0, height = 0, simple = false;
        const floats = (ptr, size) => new Float32Array(memory.buffer, ptr, size);

        function prepare(w, h) {
            if (w === width && h === height) return;
            width = canvas.width = w;
            height = canvas.height = h;
            gl.viewport(0, 0, width, height);
            gl.bindFramebuffer(gl.FRAMEBUFFER, target);
            gl.bindTexture(gl.TEXTURE_2D, color);
            gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, width, height, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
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
            if (item.detail) gl.uniform1f(item.detail, simple ? 1.0 : 0.0);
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
            draw(time, view) {
                // Never let a slow main-thread GPU accumulate work ahead of input.
                if (pending) {
                    const status = gl.clientWaitSync(pending, 0, 0);
                    if (status === gl.TIMEOUT_EXPIRED) return false;
                    gl.deleteSync(pending);
                    pending = null;
                }
                simple = view.slow && !view.highQuality;
                scale = Math.min(view.dpr, widthLimit / Math.max(view.width, view.height), 4096 / view.width, 2560 / view.height);
                prepare(Math.max(1, Math.round(view.width * scale)), Math.max(1, Math.round(view.height * scale)));
                api.frame(time, width / height, view.dinner, split);
                if (main) pending = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0);
                // Publish the initial or resized canvas only after its pixels
                // exist. This wait is restricted to the dedicated worker.
                else if (view.present) gl.finish();
                return true;
            },
            stats() {
                return { width, height, triangles: count / 3, memory: memory.buffer.byteLength };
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

    globalThis.festivalRenderer = async function render(canvas, url, view, report, signal) {
        let lost = false, disposed = false, frame = 0, elapsed = 0, lastTime = 0;
        let total = 0, sample = 0, interval = 0, overloaded = 0, resized = false;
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
            const response = await fetch(url, { mode: 'same-origin', credentials: 'omit', signal });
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
            if (lastTime && now - lastTime < interval - 1) {
                frame = requestAnimationFrame(tick);
                return;
            }
            const diff = lastTime ? now - lastTime : 0;
            lastTime = now;
            if (!view.paused) elapsed = (elapsed + Math.min(diff, 350) * .001) % 180;
            try {
                if (!pipeline.draw(elapsed, { ...view, slow: overloaded > 1, present: !total || resized })) {
                    frame = requestAnimationFrame(tick);
                    return;
                }
            } catch {
                report({ type: 'loss' });
                return;
            }
            total++;
            if (resized || total === 1 || ++sample === 90) {
                resized = false;
                const avg = sample ? (now - started) / sample : 0;
                if (avg > 44) overloaded++;
                else if (avg > 0 && avg < 27) overloaded = 0;
                interval = overloaded > 1 && !view.highQuality ? 40 : 0;
                report({ type: 'frame', ...pipeline.stats(), frames: total, average: avg });
                started = now;
                sample = 0;
            }
            if (!view.paused) frame = requestAnimationFrame(tick);
        }
        let started = performance.now();
        function update(next) {
            const wasStopped = view.paused || view.suspended;
            resized ||= view.width !== next.width || view.height !== next.height || view.dpr !== next.dpr;
            view = next;
            if (resized || wasStopped || view.suspended || view.paused) {
                lastTime = 0;
                started = performance.now();
                sample = 0;
            }
            cancelAnimationFrame(frame);
            if (!disposed && !view.suspended) frame = requestAnimationFrame(tick);
        }
        update(view);
        return { update, dispose };
    };
})();
