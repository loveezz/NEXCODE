"use client";
import { useRef, useState } from "react";
import { X, ZoomIn, ZoomOut } from "lucide-react";
import { apiUrl } from "@/lib/runtime";
import { Button } from "./ui/button";

export default function SubmissionImage({ id }: { id: number }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [zoomed, setZoomed] = useState(false);
  const [error, setError] = useState(false);
  const src = apiUrl("/submissions/" + id + "/image");
  if (error)
    return (
      <p className="form-error" role="alert">
        Не удалось загрузить изображение.
      </p>
    );
  return (
    <div className="submission-image">
      <button
        type="button"
        className="submission-image-button"
        aria-label="Открыть изображение решения"
        onClick={() => dialog.current?.showModal()}
      >
        <img
          src={src}
          alt="Изображение решения"
          onError={() => setError(true)}
        />
        <span>
          <ZoomIn size={16} /> Открыть изображение
        </span>
      </button>
      <dialog
        ref={dialog}
        className="submission-image-dialog"
        aria-label="Изображение решения"
        onClose={() => setZoomed(false)}
      >
        <div className="submission-image-tools">
          <Button
            variant="secondary"
            size="sm"
            onClick={() => setZoomed(!zoomed)}
          >
            {zoomed ? <ZoomOut size={16} /> : <ZoomIn size={16} />}
            {zoomed ? "Вписать в окно" : "Увеличить"}
          </Button>
          <button
            className="icon-button"
            aria-label="Закрыть изображение"
            onClick={() => dialog.current?.close()}
          >
            <X size={20} />
          </button>
        </div>
        <div className="submission-image-viewport">
          <img
            src={src}
            alt="Изображение решения"
            className={zoomed ? "zoomed" : ""}
          />
        </div>
      </dialog>
    </div>
  );
}
