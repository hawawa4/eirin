//! Raw FITS header cards: read them, and set cards in a written file without touching its pixels.
//!
//! The writers in `fits` keep only an allowlist of keywords (no site coordinates or device IDs
//! by default). A job adds what its caller asks for afterwards, with [`set_cards`]: the header is
//! rewritten in place when it still fits its 2880-byte blocks, otherwise the file is copied once.

use std::fs::{self, File, OpenOptions};
use std::io::{BufReader, BufWriter, Read, Seek, SeekFrom, Write};
use std::path::Path;

use crate::error::{Result, StageError};

const BLOCK: usize = 2880;
const CARD: usize = 80;
/// Header size limit when looking for END (a FITS header is rarely more than a few blocks).
const MAX_HEADER_BLOCKS: usize = 64;

/// A header card's value.
#[derive(Debug, Clone, PartialEq)]
pub enum CardValue {
    Str(String),
    Int(i64),
    Float(f64),
    Bool(bool),
}

/// The primary header's cards (80 characters each, END excluded) and its length in bytes.
pub fn read_cards(path: &Path) -> Result<(Vec<String>, usize)> {
    let mut f = BufReader::new(File::open(path)?);
    let mut cards = Vec::new();
    let mut block = vec![0u8; BLOCK];
    for nblock in 1..=MAX_HEADER_BLOCKS {
        f.read_exact(&mut block)
            .map_err(|e| StageError::new(format!("{}: reading the FITS header: {e}", path.display())))?;
        for card in block.chunks(CARD) {
            let s: String = card.iter().map(|&b| if b.is_ascii() { b as char } else { '?' }).collect();
            if s.starts_with("END") && s[3..].trim().is_empty() {
                return Ok((cards, nblock * BLOCK));
            }
            cards.push(s);
        }
    }
    Err(StageError::new(format!("{}: no END card in the FITS header", path.display())))
}

/// The keyword of a card ("" for blank cards).
pub fn card_key(card: &str) -> &str {
    card.get(..8).unwrap_or(card).trim_end()
}

/// The first card with this keyword.
pub fn find_card<'a>(cards: &'a [String], key: &str) -> Option<&'a String> {
    cards.iter().find(|c| card_key(c) == key)
}

fn valid_key(key: &str) -> bool {
    !key.is_empty()
        && key.len() <= 8
        && key.bytes().all(|b| b.is_ascii_uppercase() || b.is_ascii_digit() || b == b'-' || b == b'_')
}

/// Format one card: `KEY     = value / comment`, at most 80 characters.
pub fn format_card(key: &str, value: &CardValue, comment: Option<&str>) -> Result<String> {
    if !valid_key(key) || matches!(key, "SIMPLE" | "BITPIX" | "NAXIS" | "NAXIS1" | "NAXIS2" | "NAXIS3" | "EXTEND" | "END" | "BZERO" | "BSCALE") {
        return Err(StageError::new(format!("header keyword {key:?} can't be set")));
    }
    let val = match value {
        CardValue::Str(s) => {
            let clean: String = s.chars().map(|c| if c.is_ascii() && !c.is_ascii_control() { c } else { '?' }).collect();
            let quoted = clean.replace('\'', "''");
            format!("'{quoted:<8}'")
        }
        CardValue::Int(i) => format!("{i:>20}"),
        CardValue::Float(f) => {
            if !f.is_finite() {
                return Err(StageError::new(format!("header keyword {key}: value is not a number")));
            }
            let s = format!("{f:.10E}").replace("E", "E+").replace("E+-", "E-");
            format!("{s:>20}")
        }
        CardValue::Bool(b) => format!("{:>20}", if *b { "T" } else { "F" }),
    };
    let mut card = format!("{key:<8}= {val}");
    if card.len() > CARD {
        return Err(StageError::new(format!("header keyword {key}: value too long")));
    }
    if let Some(c) = comment.filter(|c| !c.is_empty()) {
        let c: String = c.chars().map(|ch| if ch.is_ascii() && !ch.is_ascii_control() { ch } else { '?' }).collect();
        card.push_str(" / ");
        card.push_str(&c);
        card.truncate(CARD); // a long comment is cut
    }
    Ok(format!("{card:<80}"))
}

/// Set `cards` (whole 80-character cards, as [`format_card`] makes them) in the FITS file at
/// `path`, replacing any card with the same keyword. Pixels are not read.
pub fn set_cards(path: &Path, cards: &[String]) -> Result<()> {
    if cards.is_empty() {
        return Ok(());
    }
    let (mut old, old_len) = read_cards(path)?;
    let keys: Vec<&str> = cards.iter().map(|c| card_key(c)).collect();
    // Insert before trailing HISTORY/COMMENT cards would be nicer, but order is free in FITS;
    // keep it simple: drop the old ones and append.
    old.retain(|c| !keys.contains(&card_key(c)));
    for c in cards {
        if c.len() != CARD {
            return Err(StageError::new(format!("bad header card length {}: {c:?}", c.len())));
        }
        old.push(c.clone());
    }
    let mut hdr = String::with_capacity((old.len() + 1) * CARD);
    for c in &old {
        hdr.push_str(c);
    }
    hdr.push_str(&format!("{:<80}", "END"));
    while hdr.len() % BLOCK != 0 {
        hdr.push(' ');
    }

    if hdr.len() == old_len {
        let mut f = OpenOptions::new().write(true).open(path)?;
        f.seek(SeekFrom::Start(0))?;
        f.write_all(hdr.as_bytes())?;
        f.sync_all()?;
        return Ok(());
    }
    // The header grew by a block: copy the data after the new header.
    let tmp = crate::paths::temp_beside(path);
    let res = (|| -> Result<()> {
        let mut src = File::open(path)?;
        src.seek(SeekFrom::Start(old_len as u64))?;
        let mut dst = BufWriter::with_capacity(4 << 20, File::create(&tmp)?);
        dst.write_all(hdr.as_bytes())?;
        std::io::copy(&mut src, &mut dst)?;
        dst.flush()?;
        Ok(())
    })();
    if let Err(e) = res {
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    fs::rename(&tmp, path)?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fits::{read_fits, write_rgb_f32_fits, FitsHeader};

    fn tmp(name: &str) -> std::path::PathBuf {
        let d = std::env::temp_dir().join(format!("eirin_stack_cards_{name}_{}", std::process::id()));
        let _ = fs::remove_dir_all(&d);
        fs::create_dir_all(&d).unwrap();
        d
    }

    #[test]
    fn formats_cards() {
        let c = format_card("EIRINSTK", &CardValue::Str("stack".into()), Some("Stacked by Eirin")).unwrap();
        assert_eq!(c.len(), 80);
        assert!(c.starts_with("EIRINSTK= 'stack   ' / Stacked by Eirin"));
        let c = format_card("STACKCNT", &CardValue::Int(826), None).unwrap();
        assert_eq!(c.trim_end(), "STACKCNT=                  826");
        let c = format_card("OBJECT", &CardValue::Str("it's".into()), None).unwrap();
        assert!(c.starts_with("OBJECT  = 'it''s   '"));
        assert!(format_card("NAXIS", &CardValue::Int(2), None).is_err());
        assert!(format_card("lower", &CardValue::Int(2), None).is_err());
        assert!(format_card("TOOLONGKEY", &CardValue::Int(2), None).is_err());
    }

    #[test]
    fn sets_cards_in_place_and_when_the_header_grows() {
        let d = tmp("set");
        let p = d.join("a.fit");
        let (w, h) = (7usize, 5usize);
        let r: Vec<f32> = (0..w * h).map(|i| i as f32 / 100.0).collect();
        let mut hdr = FitsHeader::default();
        hdr.set_str("OBJECT", "M 42");
        write_rgb_f32_fits(&p, w, h, &r, &r, &r, Some(&hdr), Some(3), &[]).unwrap();
        let before = read_fits(&p).unwrap();

        // A few cards fit in the existing block.
        set_cards(&p, &[
            format_card("EIRINSTK", &CardValue::Str("stack".into()), Some("Stacked by Eirin")).unwrap(),
            format_card("OBJECT", &CardValue::Str("M 43".into()), None).unwrap(),
        ]).unwrap();
        let img = read_fits(&p).unwrap();
        assert_eq!(img.header.get_str("EIRINSTK"), Some("stack"));
        assert_eq!(img.header.get_str("OBJECT"), Some("M 43"));
        assert_eq!(img.header.get_f64("STACKCNT"), Some(3.0));
        assert_eq!(img.data, before.data);

        // Many cards: the header needs another block.
        let many: Vec<String> = (0..60)
            .map(|i| format_card(&format!("K{i}"), &CardValue::Float(i as f64 * 0.5), None).unwrap())
            .collect();
        set_cards(&p, &many).unwrap();
        let img = read_fits(&p).unwrap();
        assert_eq!(img.header.get_f64("K59"), Some(29.5));
        assert_eq!(img.header.get_str("EIRINSTK"), Some("stack"));
        assert_eq!(img.data, before.data);
        let (cards, len) = read_cards(&p).unwrap();
        assert!(len > BLOCK);
        assert_eq!(cards.iter().filter(|c| card_key(c) == "OBJECT").count(), 1);
        let _ = fs::remove_dir_all(&d);
    }
}
