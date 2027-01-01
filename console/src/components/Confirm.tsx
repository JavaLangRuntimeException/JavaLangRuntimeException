import { useEffect, useRef, useState } from "react";
import { btn, btnDanger, btnPrimary } from "./Form";

// 確認の画面。ブラウザの window.confirm は、アプリの中のブラウザなどで止められると何も出ず、
// 押しても何も起きないように見える。自分の画面で出す
type Request = { message: string; action: string; danger: boolean; resolve: (ok: boolean) => void };

let show: ((r: Request) => void) | undefined;

/** 確認を出し、進めるなら true。action は進めるボタンの名前 */
export function confirmAction(message: string, { action = "消す", danger = true }: { action?: string; danger?: boolean } = {}): Promise<boolean> {
  return new Promise((resolve) => (show ? show({ message, action, danger, resolve }) : resolve(false)));
}

/** confirmAction の出る場所。画面の骨組みに 1 つだけ置く */
export function ConfirmHost() {
  const [request, setRequest] = useState<Request | null>(null);
  const dialog = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    show = (next) =>
      setRequest((prev) => {
        prev?.resolve(false);
        return next;
      });
    return () => {
      show = undefined;
    };
  }, []);
  useEffect(() => {
    if (request && !dialog.current?.open) dialog.current?.showModal();
  }, [request]);

  if (!request) return null;
  const answer = (ok: boolean) => {
    request.resolve(ok);
    setRequest(null);
  };
  return (
    <dialog
      ref={dialog}
      aria-labelledby="confirm-message"
      // Esc と、スマホの「戻る」
      onCancel={(e) => {
        e.preventDefault();
        answer(false);
      }}
      className="m-auto w-[min(28rem,calc(100vw-2rem))] rounded-xl border border-line bg-surface p-5 text-ink shadow-lg backdrop:bg-black/40"
    >
      <p id="confirm-message" className="break-words">
        {request.message}
      </p>
      <div className="mt-5 flex justify-end gap-3">
        <button type="button" className={btn} onClick={() => answer(false)}>
          やめる
        </button>
        <button type="button" className={request.danger ? btnDanger : btnPrimary} onClick={() => answer(true)}>
          {request.action}
        </button>
      </div>
    </dialog>
  );
}
