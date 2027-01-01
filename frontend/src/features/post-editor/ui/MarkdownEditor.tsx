import { useEffect, useEffectEvent, useRef } from "react";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { markdown } from "@codemirror/lang-markdown";
import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
import { EditorState, Transaction } from "@codemirror/state";
import { drawSelection, dropCursor, EditorView, keymap } from "@codemirror/view";
import { tags } from "@lezer/highlight";
import { blockInsert } from "../lib/insert";

const theme = EditorView.theme({
  "&": { height: "100%", color: "var(--color-text-primary)", backgroundColor: "var(--color-background-primary-default)", fontSize: "14px" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": { fontFamily: "var(--font-mono)", lineHeight: "1.8" },
  ".cm-content": { padding: "16px 20px", caretColor: "var(--color-text-primary)" },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--color-accent-400)", borderLeftWidth: "2px" },
  ".cm-selectionBackground, &.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground": { backgroundColor: "color-mix(in srgb, var(--color-accent-400) 30%, transparent)" },
}, { dark: true });

const highlight = HighlightStyle.define([
  { tag: tags.heading, fontWeight: "700" },
  { tag: tags.strong, fontWeight: "700" },
  { tag: tags.emphasis, fontStyle: "italic" },
  { tag: [tags.link, tags.url], color: "var(--color-accent-300)" },
  { tag: [tags.monospace, tags.quote], color: "var(--color-text-secondary)" },
  { tag: [tags.processingInstruction, tags.contentSeparator], color: "var(--color-text-tertiary)" },
]);

const imagesOf = (data: DataTransfer | null) => [...(data?.files ?? [])].filter((f) => f.type.startsWith("image/"));

/**
 * Markdown の入力欄。画像をドロップすると、アップロードしてその位置に入れる（貼り付けならカーソルの位置）。
 * value は最初の内容だけ（書いている途中に外から変えない）
 */
export function MarkdownEditor({ value, onChange, onUpload, onError }: { value: string; onChange: (v: string) => void; onUpload: (file: File) => Promise<string>; onError: (message: string) => void }) {
  const root = useRef<HTMLDivElement>(null);
  const change = useEffectEvent(onChange);
  const upload = useEffectEvent(onUpload);
  const fail = useEffectEvent(onError);
  const initial = useRef(value);

  useEffect(() => {
    let closed = false;
    const insertImages = async (view: EditorView, files: File[], at: number) => {
      // 置き終わるまでは目印を入れておく。その間に前後を書いても、目印を探して入れ替えるのでずれない
      const jobs = files.map((file, i) => ({ file, mark: `![アップロード中 ${Date.now().toString(36)}-${i}: ${file.name.replace(/[[\]]/g, " ")}]()` }));
      const { from, to, insert, cursor } = blockInsert(view.state.doc.toString(), at, jobs.map((j) => j.mark));
      view.dispatch({ changes: { from, to, insert }, selection: { anchor: cursor }, annotations: Transaction.addToHistory.of(false) });
      view.focus();
      for (const { file, mark } of jobs) {
        let text = "";
        try {
          text = `![${file.name.replace(/\.[^.]+$/, "").replace(/[[\]]/g, " ")}](${await upload(file)})`;
        } catch (e) {
          fail(e instanceof Error ? e.message : String(e));
        }
        if (closed) return;
        const start = view.state.doc.toString().indexOf(mark);
        if (start >= 0) view.dispatch({ changes: { from: start, to: start + mark.length, insert: text } });
      }
    };
    const view = new EditorView({
      parent: root.current!,
      state: EditorState.create({
        doc: initial.current,
        extensions: [
          history(),
          drawSelection(),
          dropCursor(),
          EditorView.lineWrapping,
          EditorView.contentAttributes.of({ "aria-label": "本文（Markdown）" }),
          markdown(),
          syntaxHighlighting(highlight),
          theme,
          keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
          EditorView.updateListener.of((u) => u.docChanged && change(u.state.doc.toString())),
          EditorView.domEventHandlers({
            drop(e, v) {
              if (!e.dataTransfer?.files.length) return false;
              e.preventDefault();
              const files = imagesOf(e.dataTransfer);
              if (files.length === 0) fail("置けるのは画像（png・jpg・gif・webp）だけです");
              else void insertImages(v, files, v.posAtCoords({ x: e.clientX, y: e.clientY }, false));
              return true;
            },
            paste(e, v) {
              const files = imagesOf(e.clipboardData);
              if (files.length === 0) return false;
              e.preventDefault();
              void insertImages(v, files, v.state.selection.main.head);
              return true;
            },
          }),
        ],
      }),
    });
    return () => {
      closed = true;
      view.destroy();
    };
  }, []);

  return <div ref={root} className="h-full min-h-0 overflow-hidden" />;
}
