import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { CLIENT_HEADER, toApiError, type UploadResult } from "@/api/client";

function postUpload(
  repository: string,
  body: FormData,
  onProgress?: (fraction: number) => void,
): Promise<UploadResult> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/v1/repositories/${encodeURIComponent(repository)}/upload`);
    xhr.setRequestHeader(CLIENT_HEADER, "portal");
    xhr.responseType = "json";
    xhr.upload.addEventListener("progress", (e) => {
      if (e.lengthComputable) onProgress?.(e.loaded / e.total);
    });
    xhr.addEventListener("load", () => {
      if (xhr.status === 201) resolve(xhr.response as UploadResult);
      else reject(toApiError(xhr.status, xhr.response));
    });
    xhr.addEventListener("error", () => reject(new Error("network error")));
    xhr.send(body);
  });
}

export function usePortalUpload(repository: string, onSuccess: () => void) {
  const qc = useQueryClient();
  const [progress, setProgress] = useState(0);
  const upload = useMutation({
    mutationFn: (body: FormData) => {
      setProgress(0);
      return postUpload(repository, body, setProgress);
    },
    onSuccess: () => {
      onSuccess();
      void qc.invalidateQueries({ queryKey: ["components"] });
      void qc.invalidateQueries({ queryKey: ["browse"] });
    },
  });
  return { upload, progress };
}

export type PortalUpload = ReturnType<typeof usePortalUpload>;
