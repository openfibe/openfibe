// Картинки в ленте (chat-images): миниатюры по ссылке из истории, щелчок
// открывает картинку целиком. Данные просит у ядра, снимок диалога их не несёт.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { FeedImage } from "../feed/items";

const cache = new Map<string, Promise<string>>();

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function ImageStrip({ session, images }: { session: string; images: FeedImage[] }) {
  return (
    <ul className="images" aria-label="Images">
      {images.map((im, i) => (
        <li key={`${im.id}-${i}`}>
          <ChatImage session={session} image={im} />
        </li>
      ))}
    </ul>
  );
}

function ChatImage({ session, image }: { session: string; image: FeedImage }) {
  const backend = useBackend();
  const [url, setUrl] = useState("");
  const [error, setError] = useState("");
  const [open, setOpen] = useState(false);
  useEffect(() => {
    let live = true;
    const key = `${session}/${image.id}`;
    let p = cache.get(key);
    if (!p) {
      p = backend.chat.Image(session, image.id).then((d) => `data:${d.MediaType};base64,${d.Data ?? ""}`);
      cache.set(key, p);
      p.catch(() => cache.delete(key));
    }
    p.then(
      (u) => live && setUrl(u),
      (e) => live && setError(reason(e)),
    );
    return () => {
      live = false;
    };
  }, [backend, session, image.id]);
  if (error) {
    return (
      <span className="note">
        {image.name}: {error}
      </span>
    );
  }
  return (
    <>
      <button type="button" className="thumb" aria-label={`Open image ${image.name}`} disabled={!url} onClick={() => setOpen(true)}>
        {url ? <img src={url} alt={image.name} /> : image.name}
      </button>
      {open && (
        <div
          className="image-view"
          role="dialog"
          aria-label={image.name}
          onClick={() => setOpen(false)}
          onKeyDown={(e) => e.key === "Escape" && setOpen(false)}
        >
          <img src={url} alt={image.name} />
          <button type="button" autoFocus aria-label="Close image" onClick={() => setOpen(false)}>
            ×
          </button>
        </div>
      )}
    </>
  );
}

// resetImageCache — для тестов.
export function resetImageCache() {
  cache.clear();
}
