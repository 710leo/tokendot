// QR codes of the website's page in each interface language, which the receipt
// prints. Each is a list of rows, the dark modules as the bits of a hex number,
// the leftmost module the highest bit. Byte mode, error correction level M, made
// with segno (`segno.make_qr(url, error='m', boost_error=False, mode='byte')`);
// make them again the same way if a URL changes.

import type { Lang } from '../../lib/format';

/** The website's page in each interface language. */
export const SITE_URLS: Record<Lang, string> = {
  en: 'https://tokendot.app/',
  zh: 'https://tokendot.app/zh/',
  'zh-Hant': 'https://tokendot.app/zh-hant/',
  ja: 'https://tokendot.app/ja/',
  ko: 'https://tokendot.app/ko/',
};

const CODES: Record<Lang, { size: number; rows: string[] }> = {
  // Version 2, 25 x 25.
  en: { size: 25, rows: ['1fd3c7f', '1048041', '175e85d', '1745e5d', '174995d', '105a041', '1fd557f', '000a100', '1465225', '031c76b', '08c0e3d', '05ad3e8', '1c6a541', '0334b63', '1e5a38d', '03885f8', '1af3ff2', '0011111', '1fd9d51', '104b312', '174cff1', '1744996', '17560bb', '10489b0', '1fd7949'] },
  // Version 2, 25 x 25.
  zh: { size: 25, rows: ['1fd6c7f', '104d041', '175585d', '174de5d', '174c95d', '1054041', '1fd557f', '0006100', '1467225', '111476b', '00e5e3d', '14ab3e8', '0b7f541', '0589b63', '1a4538d', '03bb5f8', '187d3f2', '0014d11', '1fdf551', '104c310', '174b3f2', '1740996', '1752cbb', '104b1b0', '1fdd549'] },
  // Version 3, 29 x 29.
  'zh-Hant': { size: 29, rows: ['1fcb9e7f', '105e7a41', '174cd75d', '1741e15d', '17594e5d', '10408f41', '1fd5557f', '0006dd00', '15446b12', '06b460c9', '1de885b7', '09982ac2', '104d18cb', '1db9b9c9', '07f075eb', '118edeba', '10ec68cb', '082461cd', '17ec88a3', '0d372a5a', '15c419f0', '0019bf17', '1fc1735b', '104ed918', '175d7df2', '174b6334', '1755dab9', '1042af22', '1fdc957b'] },
  // Version 2, 25 x 25.
  ja: { size: 25, rows: ['1fcbc7f', '105e041', '175455d', '1751b5d', '174745d', '1047041', '1fd557f', '0011100', '105dfce', '08ad23e', '1cc738b', '0b383a9', '0c55541', '1734b22', '14cbe3b', '14860ad', '15c7ff4', '0011910', '1fc7551', '1045311', '174dff4', '17414c3', '174410d', '104a5f1', '1fdd549'] },
  // Version 2, 25 x 25.
  ko: { size: 25, rows: ['1fce67f', '1056a41', '174e25d', '174545d', '175f35d', '1046a41', '1fd557f', '000ab00', '154b812', '173cdc1', '125b497', '17ae942', '0d77feb', '072b1c9', '12d3927', '0a2df52', '135f9f8', '001231b', '1fcdf5b', '1046d1a', '17599f8', '174e33c', '1750a11', '104df1a', '1fd3fe3'] },
};

/** The code for lang's page as rows of modules, true for dark. */
export function qrModules(lang: Lang): boolean[][] {
  const { size, rows } = CODES[lang];
  return rows.map(hex => {
    const v = parseInt(hex, 16);
    return Array.from({ length: size }, (_, i) => ((v >> (size - 1 - i)) & 1) === 1);
  });
}
