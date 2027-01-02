"use client";

import { create } from "zustand";
import { persist } from "zustand/middleware";

// The sidebar's company switcher; null means "all companies". Pages pass the
// id to the server, which filters: findings (list, groups, asset tree, stat
// cards) and tasks take `company`, assets take `company_id`, traffic takes
// `company`.
type CompanyState = {
  companyId: number | null;
  setCompany: (id: number | null) => void;
};

export const useCompanyStore = create<CompanyState>()(
  persist(
    (set) => ({
      companyId: null,
      setCompany: (id) => set({ companyId: id }),
    }),
    {
      name: "artex-active-company",
      version: 1,
      partialize: ({ companyId }) => ({ companyId }),
      // Version 0 persisted the display name too. Migrate immediately so the
      // old name is removed from storage on reload, even before another switch.
      migrate: (persistedState) => {
        const companyId = (persistedState as { companyId?: unknown } | null)?.companyId;
        return {
          companyId:
            typeof companyId === "number" && Number.isSafeInteger(companyId) && companyId > 0 ? companyId : null,
        };
      },
    },
  ),
);

// useActiveCompany returns the active company id as the `company` query value,
// or undefined when every company is in view.
export function useActiveCompany(): string | undefined {
  const companyId = useCompanyStore((s) => s.companyId);
  return companyId === null ? undefined : String(companyId);
}

// useActiveCompanyID is the numeric id, for filters that take an id.
export function useActiveCompanyID(): number | null {
  return useCompanyStore((s) => s.companyId);
}
