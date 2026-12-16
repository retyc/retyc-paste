// Unit tests run in English: the strings of the catalog that pages ship to the browser.
import en from "../src/i18n/en.json";
import { setCatalog } from "../src/ts/i18n";

setCatalog(Object.fromEntries(Object.entries(en).filter(([k]) => k.startsWith("js."))));
