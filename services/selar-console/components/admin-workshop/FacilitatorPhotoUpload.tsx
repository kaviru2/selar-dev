"use client";

// FacilitatorPhotoUpload.tsx — upload a photo on a participant's behalf
// (when they ticked "a facilitator will photograph it").

import { useState } from "react";
import { useRouter } from "next/navigation";
import { uploadWorkshopPhoto } from "@/lib/workshop";

export function FacilitatorPhotoUpload({ code }: { code: string }) {
  const router = useRouter();
  const [kind, setKind] = useState("drawing");
  const [status, setStatus] = useState("");
  return (
    <form className="wsa-unlock" onSubmit={(e) => e.preventDefault()}>
      <label>Photo type
        <select value={kind} onChange={(e) => setKind(e.target.value)}>
          <option value="drawing">Day 1 drawing</option>
          <option value="map">Day 7 memory map</option>
          <option value="redesign">Day 7 green-pen redesign</option>
        </select>
      </label>
      <label>Photo (uploads as soon as you choose it)
        <input
          type="file"
          accept="image/jpeg,image/png,image/webp,image/*"
          capture="environment"
          onChange={async (e) => {
            const f = e.target.files?.[0];
            if (!f) return;
            setStatus("Uploading…");
            try {
              await uploadWorkshopPhoto(`/api/admin/workshop/participants/${encodeURIComponent(code)}/photos?kind=${kind}`, f);
              setStatus("Uploaded");
              e.target.value = "";
              router.refresh();
            } catch (err) {
              setStatus((err as Error).message);
            }
          }}
        />
      </label>
      {status && <span className="adm-muted" role="status">{status}</span>}
    </form>
  );
}
