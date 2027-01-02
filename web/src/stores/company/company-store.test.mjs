import assert from "node:assert/strict";
import test from "node:test";

const key = "artex-active-company";
let moduleRevision = 0;

async function loadStore() {
  const { useCompanyStore } = await import(`./company-store.ts?revision=${++moduleRevision}`);
  return useCompanyStore;
}

function mockStorage(t, value) {
  const original = Object.getOwnPropertyDescriptor(globalThis, "window");
  const data = new Map(value === undefined ? [] : [[key, JSON.stringify(value)]]);
  Object.defineProperty(globalThis, "window", {
    configurable: true,
    value: {
      localStorage: {
        getItem: (name) => data.get(name) ?? null,
        setItem: (name, value) => data.set(name, value),
        removeItem: (name) => data.delete(name),
      },
    },
  });
  t.after(() => {
    if (original) {
      Object.defineProperty(globalThis, "window", original);
    } else {
      Reflect.deleteProperty(globalThis, "window");
    }
  });
  return data;
}

test("migrates the previous persisted selection and immediately removes its display name", async (t) => {
  const data = mockStorage(t, {
    state: { companyId: 42, companyName: "Fictional Company" },
    version: 0,
  });
  const store = await loadStore();

  assert.equal(store.getState().companyId, 42);
  assert.equal(Object.hasOwn(store.getState(), "companyName"), false);
  assert.deepEqual(JSON.parse(data.get(key)), { state: { companyId: 42 }, version: 1 });
});

test("remembers only the company ID and restores all companies after clearing", async (t) => {
  const data = mockStorage(t);
  const store = await loadStore();

  assert.equal(store.getState().companyId, null);
  store.getState().setCompany(17);
  assert.deepEqual(JSON.parse(data.get(key)), { state: { companyId: 17 }, version: 1 });

  const reloaded = await loadStore();
  assert.equal(reloaded.getState().companyId, 17);
  reloaded.getState().setCompany(null);
  assert.deepEqual(JSON.parse(data.get(key)), { state: { companyId: null }, version: 1 });
  assert.equal((await loadStore()).getState().companyId, null);
});

test("discards an invalid legacy ID and its display name", async (t) => {
  const data = mockStorage(t, {
    state: { companyId: "invalid", companyName: "Fictional Company" },
    version: 0,
  });
  const store = await loadStore();

  assert.equal(store.getState().companyId, null);
  assert.deepEqual(JSON.parse(data.get(key)), { state: { companyId: null }, version: 1 });
});
