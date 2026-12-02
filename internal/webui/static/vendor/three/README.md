# three.js (vendored)

The Map page (`map.html`) draws route maps with three.js. The console's
Content-Security-Policy allows only same-origin scripts and no inline import
map, so the library ships inside the binary instead of loading from a CDN.

| File | Source | Change |
| --- | --- | --- |
| `three.module.js` | `three@0.160.0/build/three.module.js` | none |
| `OrbitControls.js` | `three@0.160.0/examples/jsm/controls/OrbitControls.js` | `from 'three'` → `from './three.module.js'` |
| `LICENSE` | `three@0.160.0/LICENSE` | none (MIT) |

Downloaded from `https://cdn.jsdelivr.net/npm/three@0.160.0/`. SHA-256 after
the change above:

```
76dea8151bc9352aef3528b4262e249b2604f62543828328db978d060d61a495  three.module.js
6b2f7df940a94e9aefe48466d8722c882e1430072c1dd680e978e0d70527ff00  OrbitControls.js
```

To upgrade, replace both files from the same release, reapply the import
change, and update this table and the hashes.
