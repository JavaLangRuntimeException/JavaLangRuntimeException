import { Legend } from "@/components/Form";
import { Mono } from "@/components/Page";

/** 一覧に出す、見られる人の印 */
export function VisibilityBadge({ isPublic }: { isPublic: boolean }) {
  return <span className={`rounded px-1.5 py-0.5 text-xs whitespace-nowrap ${isPublic ? "bg-accent-soft text-accent" : "bg-surface-2 text-ink-2"}`}>{isPublic ? "公開" : "自分だけ"}</span>;
}

/** 「自分だけ」か「公開」か。公開を選んだら、だれでも開けることと URL を必ず見せる */
export function VisibilityField({ value, onChange, name, publicHost, warning, info }: { value: boolean; onChange: (v: boolean) => void; name: string; publicHost: string; warning?: string; info?: string }) {
  return (
    <fieldset>
      <Legend info={info ?? "「自分だけ」は Cloudflare Access のログインが要ります。「公開」にすると、ログインの要る URL に加えて、ログインなしの URL がもう 1 つ増えます。公開をやめると、その URL は使えなくなります。"}>見られる人</Legend>
      <div className="flex flex-wrap gap-2">
        {[false, true].map((p) => (
          <label key={String(p)} className={`cursor-pointer rounded border px-3 py-2 has-focus-visible:outline-2 ${value === p ? "border-accent bg-accent-soft" : "border-line-strong hover:bg-surface-2"}`}>
            <input type="radio" name={name} className="sr-only" checked={value === p} onChange={() => onChange(p)} />
            <span className="block font-medium text-ink">{p ? "公開（だれでも）" : "自分だけ"}</span>
            <span className="block text-xs text-muted">{p ? "ログインなしで開ける" : "Cloudflare Access のログインが要る"}</span>
          </label>
        ))}
      </div>
      {value && (
        <p role="status" className="mt-2 rounded border border-line bg-surface-2 px-3 py-2 text-warn">
          保存すると、<Mono>https://{publicHost}</Mono> をだれでも開けるようになります。{warning}
        </p>
      )}
    </fieldset>
  );
}
