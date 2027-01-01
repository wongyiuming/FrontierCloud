(() => {
    const RETRY_BASE_MS = 350;
    const RETRY_MAX_MS = 3000;
    const RETRY_EXPONENT_CAP = 4;
    const READ_IDLE_MS = 30000;

    function installContinuousAudioFetchRetry() {
        if (typeof PLAYER_KIND === 'undefined' || PLAYER_KIND !== 'audio') return;
        if (window.frontierCloudContinuousFetchRetry?.installed) return;

        const nativeFetch = window.fetch.bind(window);
        let retryCount = 0;
        let resumeCount = 0;

        function mediaStreamRequest(input, init) {
            if (init?.credentials !== 'same-origin') return false;
            const raw = typeof input === 'string' || input instanceof URL
                ? String(input)
                : String(input?.url || '');
            if (!raw) return false;
            try {
                const url = new URL(raw, window.location.href);
                return url.origin === window.location.origin
                    && url.pathname === '/api/v1/media/stream';
            } catch (_error) {
                return false;
            }
        }

        function currentPlaybackGeneration() {
            try {
                return typeof playerSwitchSequence === 'number' ? playerSwitchSequence : null;
            } catch (_error) {
                return null;
            }
        }

        function generationIsCurrent(generation) {
            if (generation === null) return true;
            try {
                return typeof playerSwitchSequence === 'number' && playerSwitchSequence === generation;
            } catch (_error) {
                return false;
            }
        }

        function stalePlaybackError() {
            try {
                return new DOMException('Playback changed', 'AbortError');
            } catch (_error) {
                const error = new Error('Playback changed');
                error.name = 'AbortError';
                return error;
            }
        }

        function retryDelay(attempt) {
            return Math.min(RETRY_MAX_MS, RETRY_BASE_MS * (2 ** Math.min(attempt, RETRY_EXPONENT_CAP)));
        }

        async function waitForRetry(attempt, generation, signal) {
            if (!generationIsCurrent(generation) || signal?.aborted) throw stalePlaybackError();
            const delay = retryDelay(attempt);
            await new Promise((resolve, reject) => {
                const finish = () => {
                    signal?.removeEventListener('abort', abort);
                    resolve();
                };
                const abort = () => {
                    window.clearTimeout(timer);
                    signal?.removeEventListener('abort', abort);
                    reject(signal.reason || stalePlaybackError());
                };
                const timer = window.setTimeout(finish, delay);
                signal?.addEventListener('abort', abort, {once: true});
            });
            if (!generationIsCurrent(generation) || signal?.aborted) throw stalePlaybackError();
        }

        function contentRange(headers) {
            const raw = String(headers?.get?.('Content-Range') || '');
            const match = /^bytes\s+(\d+)-(\d+)\/(\d+|\*)$/i.exec(raw);
            if (!match) return null;
            return {
                start: Number(match[1]),
                end: Number(match[2]),
                total: match[3] === '*' ? 0 : Number(match[3]),
            };
        }

        function requestHeaders(input, init) {
            return new Headers(init?.headers !== undefined ? init.headers : input?.headers || {});
        }

        function requestedRangeOffset(input, init) {
            if (String(init?.method || input?.method || 'GET').toUpperCase() !== 'GET') return null;
            const headers = requestHeaders(input, init);
            if (!headers.has('Range')) return 0;
            const raw = String(headers.get('Range'));
            const match = /^bytes=(\d+)-$/i.exec(raw);
            const offset = match ? Number(match[1]) : NaN;
            return Number.isSafeInteger(offset) && offset >= 0 ? offset : null;
        }

        // Only an outstanding header or body read can time out. MSE may stop
        // pulling for minutes while paused or while its playback window is full.
        function transferAttempt(parent) {
            const controller = new AbortController();
            const abort = () => controller.abort(parent.reason);
            parent.addEventListener('abort', abort, {once: true});
            return {
                signal: controller.signal,
                release() { parent.removeEventListener('abort', abort); },
                async read(operation) {
                    const timer = window.setTimeout(() => controller.abort(), READ_IDLE_MS);
                    try { return await operation(); }
                    finally { window.clearTimeout(timer); }
                },
            };
        }

        async function requestUntilReadable(input, init, offset, generation, identity = null) {
            let attempt = 0;
            while (generationIsCurrent(generation) && !init?.signal?.aborted) {
                let response = null;
                const transfer = transferAttempt(init.signal);
                try {
                    const headers = new Headers(init?.headers || {});
                    if (offset > 0) headers.set('Range', `bytes=${offset}-`);
                    if (offset > 0 && identity?.etag) headers.set('If-Range', identity.etag);
                    response = await transfer.read(() => nativeFetch(input, {...init, headers, signal: transfer.signal}));
                    // A seek anchor is atomic. Retry an interrupted document
                    // whole, without ever combining JSON bytes with audio.
                    const seekType = 'application/vnd.frontiercloud.mp3-seek+json';
                    if (headers.get('Accept')?.startsWith(seekType + ';')) {
                        if (response.status === 204) return {response, transfer, metadata:true};
                        if (response.status === 200 && response.headers.get('Content-Type')?.split(';')[0] === seekType) {
                            const body = await transfer.read(() => response.arrayBuffer());
                            return {response:new Response(body, {headers:response.headers}), transfer, metadata:true};
                        }
                    }
                    if (response.ok && response.body && !transfer.signal.aborted && generationIsCurrent(generation)) {
                        const range = contentRange(response.headers);
                        const total = range?.total || Number(response.headers.get('Content-Length'));
                        const sameTotal = !identity?.total || total === identity.total;
                        const etag = response.headers.get('ETag');
                        const sameObject = !identity?.etag || etag === identity.etag;
                        const exactStart = response.status === 206 && range?.start === offset
                            || offset === 0 && response.status === 200;
                        if (exactStart && sameTotal && sameObject) return {response, transfer};
                    }
                } catch (_error) {
                    // Network failures are transient for continuous-audio prefetch.
                }
                transfer.release();
                if (response?.status === 416) {
                    try { await response.body?.cancel(); } catch (_) {}
                    throw new Error('媒体请求范围无效，请重新选择文件');
                }
                if (response?.status === 429) {
                    try { await response.body?.cancel(); } catch (_) {}
                    throw new Error('媒体授权请求已达到限额，请稍后重新选择文件');
                }
                // Permission and stale-object failures
                // must hold the current song for diagnosis, not loop forever.
                if ([401, 403, 404, 409, 422].includes(response?.status)) {
                    try { await response.body?.cancel(); } catch (_) {}
                    throw new Error('媒体授权或完整性校验失败，请重新选择文件');
                }
                try {
                    await response?.body?.cancel?.();
                } catch (_error) {
                    // Best-effort cleanup only.
                }
                retryCount += 1;
                await waitForRetry(attempt, generation, init?.signal);
                attempt += 1;
            }
            throw stalePlaybackError();
        }

        async function resilientMediaFetch(input, init = {}) {
            if (!mediaStreamRequest(input, init)) return nativeFetch(input, init);
            // Only full and open-ended GET streams have a resumable byte offset.
            // Other Range forms must retain their native response bounds and headers.
            const initialOffset = requestedRangeOffset(input, init);
            if (initialOffset === null) return nativeFetch(input, init);

            const generation = currentPlaybackGeneration();
            const controller = new AbortController();
            const callerSignal = init.signal !== undefined ? init.signal : input?.signal;
            const abort = () => controller.abort(callerSignal?.reason);
            if (callerSignal?.aborted) abort();
            else callerSignal?.addEventListener('abort', abort, {once: true});
            init = {...init, headers: requestHeaders(input, init), signal: controller.signal};
            let first, transfer, metadata;
            const release = () => {
                transfer?.release();
                callerSignal?.removeEventListener('abort', abort);
            };
            try {
                ({response: first, transfer, metadata} = await requestUntilReadable(input, init, initialOffset, generation));
                if (metadata) {
                    release();
                    if (controller.signal.aborted || !generationIsCurrent(generation)) throw stalePlaybackError();
                    return first;
                }
            } catch (error) {
                release();
                throw error;
            }
            const exposedHeaders = new Headers(first.headers);
            const initialRange = contentRange(first.headers);
            let totalBytes = initialRange?.total || Number(first.headers.get('Content-Length') || 0);
            const etag = first.headers.get('ETag');
            const identity = {total: totalBytes, etag: etag && !etag.startsWith('W/') ? etag : null};
            if (totalBytes > 0) exposedHeaders.set('Content-Length', String(Math.max(0, totalBytes - initialOffset)));

            let reader = first.body.getReader();
            let offset = initialOffset;
            let closed = false;
            let stalls = 0;

            const body = new ReadableStream({
                async pull(controller) {
                    while (!closed) {
                        if (!generationIsCurrent(generation) || init?.signal?.aborted) {
                            closed = true;
                            release();
                            controller.error(stalePlaybackError());
                            return;
                        }

                        try {
                            const {done, value} = await transfer.read(() => reader.read());
                            if (closed) return;
                            if (init.signal.aborted || !generationIsCurrent(generation)) throw stalePlaybackError();
                            if (!done) {
                                stalls = 0;
                                offset += value.byteLength;
                                controller.enqueue(value);
                                return;
                            }
                            if (!totalBytes || offset >= totalBytes) {
                                closed = true;
                                release();
                                controller.close();
                                return;
                            }
                        } catch (_error) {
                            if (!generationIsCurrent(generation) || init?.signal?.aborted) {
                                closed = true;
                                release();
                                controller.error(stalePlaybackError());
                                return;
                            }
                        }

                        transfer.release();
                        try { await reader.cancel(); } catch (_error) { /* response already failed */ }
                        reader.releaseLock?.();
                        try {
                            await waitForRetry(stalls++, generation, init.signal);
                            const resumed = await requestUntilReadable(input, init, offset, generation, identity);
                            transfer = resumed.transfer;
                            if (closed || init.signal.aborted) {
                                transfer.release();
                                await resumed.response.body.cancel();
                                return;
                            }
                            const range = contentRange(resumed.response.headers);
                            if (range?.total > 0) totalBytes = range.total;
                            reader = resumed.response.body.getReader();
                            resumeCount += 1;
                        } catch (error) {
                            release();
                            throw error;
                        }
                    }
                },
                async cancel(reason) {
                    closed = true;
                    controller.abort(stalePlaybackError());
                    release();
                    try {
                        await reader.cancel(reason);
                    } catch (_error) {
                        // Best-effort cleanup only.
                    }
                },
            });

            return new Response(body, {
                status: first.status,
                statusText: first.statusText,
                headers: exposedHeaders,
            });
        }

        window.fetch = resilientMediaFetch;
        window.frontierCloudContinuousFetchRetry = {
            installed: true,
            base_delay_ms: RETRY_BASE_MS,
            max_delay_ms: RETRY_MAX_MS,
            status: () => ({retry_count: retryCount, resume_count: resumeCount}),
        };
    }

    installContinuousAudioFetchRetry();

    const host = document.getElementById('playerDirectoryLabel');
    if (!host) return;

    const rawPath = new URLSearchParams(window.location.search).get('path') || '';
    const parts = rawPath.replace(/\\/g, '/').split('/').filter(Boolean);
    const relativeParts = (parts[0] === 'music' || parts[0] === 'vido')
        ? parts.slice(1)
        : parts;
    const relativePath = relativeParts.join('/');

    host.textContent = relativePath || '当前目录';
    host.title = rawPath ? `/data/media/${rawPath}` : '';
})();
