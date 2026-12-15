// SHA-256 round constants from FIPS 180-4.
const K = [
  0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,
  0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,
  0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,
  0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,
  0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,
  0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,
  0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,
  0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2,
];

function rotate(x: number, n: number) {
  return (x >>> n) | (x << (32 - n));
}

function compress(state: Int32Array, w: Int32Array, data: DataView, offset: number) {
  for (let i = 0; i < 16; i++) w[i] = data.getInt32(offset + 4 * i);
  for (let i = 16; i < 64; i++) {
    const x = w[i - 15], y = w[i - 2];
    const s0 = rotate(x, 7) ^ rotate(x, 18) ^ (x >>> 3);
    const s1 = rotate(y, 17) ^ rotate(y, 19) ^ (y >>> 10);
    w[i] = w[i - 16] + s0 + w[i - 7] + s1;
  }
  let a = state[0], b = state[1], c = state[2], d = state[3];
  let e = state[4], f = state[5], g = state[6], h = state[7];
  for (let i = 0; i < 64; i++) {
    const t1 = h + (rotate(e, 6) ^ rotate(e, 11) ^ rotate(e, 25)) + ((e & f) ^ (~e & g)) + K[i] + w[i];
    const t2 = (rotate(a, 2) ^ rotate(a, 13) ^ rotate(a, 22)) + ((a & b) ^ (a & c) ^ (b & c));
    h = g;
    g = f;
    f = e;
    e = (d + t1) | 0;
    d = c;
    c = b;
    b = a;
    a = (t1 + t2) | 0;
  }
  state[0] += a;
  state[1] += b;
  state[2] += c;
  state[3] += d;
  state[4] += e;
  state[5] += f;
  state[6] += g;
  state[7] += h;
}

function read(blob: Blob) {
  return new Promise<ArrayBuffer>((resolve, reject) => {
    const reader = new FileReader();
    const fail = () => reject(new Error('Could not read the original file'));
    reader.onerror = reader.onabort = fail;
    reader.onload = () => {
      const result = reader.result;
      if (result instanceof ArrayBuffer && result.byteLength === blob.size) resolve(result);
      else fail();
    };
    reader.readAsArrayBuffer(blob);
  });
}

function hex(buffer: ArrayBuffer) {
  const bytes = new Uint8Array(buffer);
  let result = '';
  for (let i = 0; i < bytes.length; i++) result += ('0' + bytes[i].toString(16)).slice(-2);
  return result;
}

export async function fileSHA256(file: File, active: () => boolean) {
  // Web Crypto buffers the entire input. Keep large videos on the bounded path.
  if (window.location.protocol === 'https:' && window.crypto?.subtle?.digest && file.size <= 32 * 1024 * 1024) {
    return hex(await window.crypto.subtle.digest('SHA-256', await read(file)));
  }
  const state = new Int32Array([
    0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
  ]);
  const words = new Int32Array(64);
  // Slices end on block boundaries except for the final partial block.
  const chunk = 256 * 1024;
  const remainder = file.size % 64;
  const tail = new DataView(new ArrayBuffer(remainder < 56 ? 64 : 128));
  for (let offset = 0; offset < file.size; offset += chunk) {
    if (!active()) throw new Error('Upload cancelled');
    const data = new DataView(await read(file.slice(offset, offset + chunk)));
    let i = 0;
    for (; i + 64 <= data.byteLength; i += 64) compress(state, words, data, i);
    if (i < data.byteLength) new Uint8Array(tail.buffer).set(new Uint8Array(data.buffer, i));
  }
  tail.setUint8(remainder, 0x80);
  tail.setUint32(tail.byteLength - 8, Math.floor(file.size / 0x20000000));
  tail.setUint32(tail.byteLength - 4, file.size * 8);
  for (let i = 0; i < tail.byteLength; i += 64) compress(state, words, tail, i);
  const result = new DataView(new ArrayBuffer(32));
  for (let i = 0; i < 8; i++) result.setInt32(i * 4, state[i]);
  return hex(result.buffer);
}
