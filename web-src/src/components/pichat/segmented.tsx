import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { getLang, setLang, type Lang } from '@/lib/t'
import { cn } from '@/lib/utils'

export function Segmented({
  value,
  onValueChange,
  options,
  label,
  size = 'md',
  className,
}: {
  value: string
  onValueChange: (v: string) => void
  options: { value: string; label: string; hint?: string }[]
  label?: string
  size?: 'sm' | 'md'
  className?: string
}) {
  const sm = size === 'sm'
  return (
    <ToggleGroup
      type="single"
      spacing={0}
      value={value}
      aria-label={label}
      onValueChange={(v) => v && onValueChange(v)}
      className={cn(sm ? 'h-7' : 'h-8', 'w-fit gap-0.5 rounded-control bg-accent p-0.5', className)}
    >
      {options.map((o) => (
        <ToggleGroupItem
          key={o.value}
          value={o.value}
          title={o.hint}
          className={cn(
            sm ? 'h-6 rounded-[5px]! px-2.5 text-[12px]' : 'h-7 gap-1.5 rounded-[6px]! px-3 text-[13px]',
            'font-normal text-muted-foreground hover:bg-transparent hover:text-foreground data-[state=on]:bg-card data-[state=on]:text-foreground data-[state=on]:shadow-hairline',
          )}
        >
          {o.label}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

/** Each language is named in itself, so the picker reads the same in both interfaces. */
export const LANG_OPTIONS: { value: Lang; label: string }[] = [
  { value: 'zh', label: '中文' }, // i18n-ignore
  { value: 'en', label: 'English' },
]

/** Language switch for the login page: only this device, remembered in the browser. */
export function DeviceLangSwitch() {
  return <Segmented value={getLang()} onValueChange={(v) => setLang(v as Lang)} options={LANG_OPTIONS} label="Language" />
}
