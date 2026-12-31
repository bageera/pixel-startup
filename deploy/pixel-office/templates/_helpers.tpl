{{- define "pixel-office.fullname" -}}
{{- .Values.nameOverride | default (printf "%s-backend" .Release.Name) -}}
{{- end -}}
