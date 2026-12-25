'use strict';

// SHA-256 over a Blob, retaining one slice and one compression block at a time.
// Incremental checksums cover the original file bytes before publication.
const uploadSHA256 = (() => {
    const round = new Uint32Array([
        0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
        0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
        0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
        0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
        0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
        0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
        0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
        0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
    ]);
    const rotate = (word, shift) => (word >>> shift) | (word << (32 - shift));

    return async function hashUpload(file, checkpoint = () => {}, onProgress = () => {}) {
        const state = new Uint32Array([0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19]);
        const words = new Uint32Array(64);
        const compress = (bytes, offset) => {
            for (let i = 0; i < 16; i++) words[i] = bytes.getUint32(offset + 4 * i);
            for (let i = 16; i < 64; i++) {
                const x = words[i - 15], y = words[i - 2];
                const sigma0 = rotate(x, 7) ^ rotate(x, 18) ^ (x >>> 3);
                const sigma1 = rotate(y, 17) ^ rotate(y, 19) ^ (y >>> 10);
                words[i] = words[i - 16] + sigma0 + words[i - 7] + sigma1;
            }
            let [a, b, c, d, e, f, g, h] = state;
            for (let i = 0; i < 64; i++) {
                const sum1 = rotate(e, 6) ^ rotate(e, 11) ^ rotate(e, 25);
                const choice = (e & f) ^ (~e & g);
                const first = (h + sum1 + choice + round[i] + words[i]) | 0;
                const sum0 = rotate(a, 2) ^ rotate(a, 13) ^ rotate(a, 22);
                const majority = (a & b) ^ (a & c) ^ (b & c);
                h = g; g = f; f = e; e = (d + first) | 0;
                d = c; c = b; b = a; a = (first + sum0 + majority) | 0;
            }
            state[0] += a; state[1] += b; state[2] += c; state[3] += d;
            state[4] += e; state[5] += f; state[6] += g; state[7] += h;
        };
        const sliceSize = 1024 * 1024; // multiple of the 64-byte block
        const last = new Uint8Array(128);
        let remaining = 0;
        for (let offset = 0; offset < file.size; offset += sliceSize) {
            checkpoint();
            const slice = await file.slice(offset, Math.min(file.size, offset + sliceSize)).arrayBuffer();
            const view = new DataView(slice);
            const complete = view.byteLength - (view.byteLength % 64);
            for (let i = 0; i < complete; i += 64) compress(view, i);
            remaining = view.byteLength - complete;
            last.set(new Uint8Array(slice, complete), 0);
            onProgress(Math.min(1, (offset + view.byteLength) / Math.max(1, file.size)));
            // Let the browser paint progress and process cancellation between
            // batches instead of monopolizing its main thread for a large file.
            if ((offset + sliceSize) % (4 * sliceSize) === 0)
                await new Promise(resolve => setTimeout(resolve, 0));
        }
        checkpoint();
        last[remaining] = 0x80;
        const lengthOffset = remaining < 56 ? 56 : 120;
        const padded = new DataView(last.buffer);
        padded.setUint32(lengthOffset, Math.floor(file.size / 0x20000000));
        padded.setUint32(lengthOffset + 4, file.size * 8);
        compress(padded, 0);
        if (lengthOffset === 120) compress(padded, 64);
        return Array.from(state, word => word.toString(16).padStart(8, '0')).join('');
    };
})();
