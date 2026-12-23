const base = process.env.NEXT_PUBLIC_BASE_PATH ?? ""

/**
 * The capsicum and the wordmark. The wordmark is a mask, so it takes the text
 * colour of the theme it sits in and needs one file for both.
 */
export function BrandMark() {
  return (
    <span className="flex items-center gap-[9px]">
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img
        src={`${base}/brand/paprika-mark.png`}
        alt=""
        width={26}
        height={26}
        className="size-[26px] object-contain"
      />
      <span
        aria-hidden="true"
        className="block h-[15px] w-[52px] bg-foreground [mask-position:left_center] [mask-repeat:no-repeat] [mask-size:contain]"
        style={{ maskImage: `url(${base}/brand/paprika-wordmark.png)` }}
      />
    </span>
  )
}
