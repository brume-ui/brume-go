import { CompositeField, Field, StaticValue, TextInput, useBrume } from "@brume-ui/brume-react";
import { type DisplayProps, type FieldProps } from "@brume-ui/brume-renderer";
import type { CustomFieldDef } from "@brume-ui/brume-schema";

export interface AddressValue {
  zipcode: string;
  county: string;
  district: string;
  address: string;
}
const parts = [
  ["zipcode", "Zip code"],
  ["county", "County / city"],
  ["district", "District"],
  ["address", "Street address"],
] as const;

const addressLabels = {
  "zh-TW": { zipcode: "郵遞區號", county: "縣市", district: "鄉鎮市區", address: "地址" },
  "zh-CN": { zipcode: "邮政编码", county: "县市", district: "乡镇市区", address: "地址" },
  en: {
    zipcode: "Zip code",
    county: "County / city",
    district: "District",
    address: "Street address",
  },
};

/** One public field works at the root, in an embeds, in a repeater or in a picker draft. */
function parseAddress(value?: string): Partial<AddressValue> {
  if (!value) return {};
  try { return JSON.parse(value) ?? {}; } catch { return {}; }
}

export function AddressField({
  def,
  value,
  onChange,
  onBlur,
  errors,
  id,
  describedBy,
  invalid,
  readOnly,
  disabled,
}: FieldProps<string | undefined, CustomFieldDef>) {
  const { locale } = useBrume();
  const labels = addressLabels[locale];
  const address: AddressValue = {
    zipcode: "",
    county: "",
    district: "",
    address: "",
    ...parseAddress(value),
  };
  const part = (key: keyof AddressValue) => (
    <Field label={labels[key]} error={errors[key]?.[0]}>
      <TextInput data-brume-field-part={key} id={`${id}-${key}`} value={address[key]} readOnly={readOnly}
        onBlur={onBlur} placeholder={key === "zipcode" ? String(def.component.props?.zipcode ?? "") : undefined}
        onChange={(event) => onChange(JSON.stringify({ ...address, [key]: event.target.value }))} />
    </Field>
  );
  return <CompositeField id={id} label={def.label} description={def.help} error={errors[""]?.[0]}
    disabled={disabled} aria-describedby={describedBy} aria-invalid={invalid}
    compact={part("zipcode")} middle={part("county")} trailing={part("district")}>
    {part("address")}
  </CompositeField>;
}

export function AddressDisplay({ value }: DisplayProps) {
  const address = value as Partial<AddressValue> | null | undefined;
  return (
    <StaticValue>
      {parts
        .map(([key]) => address?.[key])
        .filter(Boolean)
        .join(", ") || "—"}
    </StaticValue>
  );
}
