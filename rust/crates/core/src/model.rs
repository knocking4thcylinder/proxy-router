//! Small value types shared by the YAML models.

use std::fmt;
use std::time::Duration as StdDuration;

use serde::de::{self, SeqAccess, Visitor};
use serde::{Deserialize, Deserializer, Serialize, Serializer};

/// A duration written the way the Go program wrote it: `12h`, `30m`, `0`.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, PartialOrd, Ord)]
pub struct Duration(pub StdDuration);

impl Duration {
    pub const ZERO: Self = Self(StdDuration::ZERO);

    pub fn secs(n: u64) -> Self {
        Self(StdDuration::from_secs(n))
    }

    pub fn as_std(self) -> StdDuration {
        self.0
    }

    pub fn is_zero(self) -> bool {
        self.0.is_zero()
    }
}

impl From<StdDuration> for Duration {
    fn from(d: StdDuration) -> Self {
        Self(d)
    }
}

impl fmt::Display for Duration {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let secs = self.0.as_secs();
        if secs == 0 {
            return f.write_str("0");
        }
        if secs % 3600 == 0 {
            return write!(f, "{}h", secs / 3600);
        }
        if secs % 60 == 0 {
            return write!(f, "{}m", secs / 60);
        }
        if secs < 60 {
            return write!(f, "{}s", secs);
        }
        write!(f, "{}m{}s", secs / 60, secs % 60)
    }
}

fn parse_duration(s: &str) -> Result<StdDuration, String> {
    let s = s.trim();
    if s.is_empty() || s == "0" {
        return Ok(StdDuration::ZERO);
    }
    humantime::parse_duration(s).map_err(|_| format!("bad duration {s:?} (use e.g. 30s, 12h)"))
}

impl<'de> Deserialize<'de> for Duration {
    fn deserialize<D: Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        struct V;
        impl Visitor<'_> for V {
            type Value = Duration;
            fn expecting(&self, f: &mut fmt::Formatter) -> fmt::Result {
                f.write_str("a duration like 30s or 12h")
            }
            fn visit_str<E: de::Error>(self, v: &str) -> Result<Self::Value, E> {
                parse_duration(v).map(Duration).map_err(E::custom)
            }
            fn visit_u64<E: de::Error>(self, v: u64) -> Result<Self::Value, E> {
                Ok(Duration(StdDuration::from_secs(v)))
            }
            fn visit_i64<E: de::Error>(self, v: i64) -> Result<Self::Value, E> {
                if v < 0 {
                    return Err(E::custom(format!("negative duration {v}")));
                }
                Ok(Duration(StdDuration::from_secs(v as u64)))
            }
        }
        d.deserialize_any(V)
    }
}

impl Serialize for Duration {
    fn serialize<S: Serializer>(&self, s: S) -> Result<S::Ok, S::Error> {
        s.serialize_str(&self.to_string())
    }
}

/// A string list that also accepts one comma-separated scalar, as the Go
/// implementation did for every routing condition.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize)]
#[serde(transparent)]
pub struct StringList(pub Vec<String>);

impl StringList {
    pub fn is_empty(&self) -> bool {
        self.0.is_empty()
    }

    pub fn len(&self) -> usize {
        self.0.len()
    }

    pub fn iter(&self) -> std::slice::Iter<'_, String> {
        self.0.iter()
    }
}

impl From<Vec<String>> for StringList {
    fn from(v: Vec<String>) -> Self {
        Self(v)
    }
}

impl From<&[&str]> for StringList {
    fn from(v: &[&str]) -> Self {
        Self(v.iter().map(|s| s.to_string()).collect())
    }
}

impl std::ops::Deref for StringList {
    type Target = [String];
    fn deref(&self) -> &Self::Target {
        &self.0
    }
}

pub fn split_csv(s: &str) -> Vec<String> {
    s.split(',')
        .map(str::trim)
        .filter(|p| !p.is_empty())
        .map(str::to_string)
        .collect()
}

impl<'de> Deserialize<'de> for StringList {
    fn deserialize<D: Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        struct V;
        impl<'de> Visitor<'de> for V {
            type Value = StringList;
            fn expecting(&self, f: &mut fmt::Formatter) -> fmt::Result {
                f.write_str("a string or a list of strings")
            }
            fn visit_str<E: de::Error>(self, v: &str) -> Result<Self::Value, E> {
                Ok(StringList(split_csv(v)))
            }
            fn visit_seq<A: SeqAccess<'de>>(self, mut seq: A) -> Result<Self::Value, A::Error> {
                let mut out = Vec::new();
                while let Some(v) = seq.next_element::<String>()? {
                    let v = v.trim().to_string();
                    if !v.is_empty() {
                        out.push(v);
                    }
                }
                Ok(StringList(out))
            }
        }
        d.deserialize_any(V)
    }
}

/// A Happ-style `min-max` range, or a single number.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Range {
    pub from: i64,
    pub to: i64,
}

impl Range {
    pub const fn new(from: i64, to: i64) -> Self {
        Self { from, to }
    }

    pub fn is_zero(&self) -> bool {
        self.from == 0 && self.to == 0
    }

    pub fn parse(s: &str) -> Result<Self, String> {
        let s = s.trim();
        let (a, b) = match s.split_once('-') {
            Some((a, b)) => (a, Some(b)),
            None => (s, None),
        };
        let from: i64 = a
            .trim()
            .parse()
            .map_err(|_| format!("{s:?} is not a range like 10-20"))?;
        let to = match b {
            Some(b) => b
                .trim()
                .parse()
                .map_err(|_| format!("{s:?} is not a range like 10-20"))?,
            None => from,
        };
        if from < 0 {
            return Err(format!("{s:?} is not a range like 10-20"));
        }
        if from > to {
            return Err(format!("{s:?}: min is larger than max"));
        }
        Ok(Self { from, to })
    }
}

impl fmt::Display for Range {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        if self.from == self.to {
            write!(f, "{}", self.from)
        } else {
            write!(f, "{}-{}", self.from, self.to)
        }
    }
}

impl<'de> Deserialize<'de> for Range {
    fn deserialize<D: Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        struct V;
        impl Visitor<'_> for V {
            type Value = Range;
            fn expecting(&self, f: &mut fmt::Formatter) -> fmt::Result {
                f.write_str("a range like 50-100 or a single number")
            }
            fn visit_str<E: de::Error>(self, v: &str) -> Result<Self::Value, E> {
                Range::parse(v).map_err(E::custom)
            }
            fn visit_i64<E: de::Error>(self, v: i64) -> Result<Self::Value, E> {
                if v < 0 {
                    return Err(E::custom(format!("negative range {v}")));
                }
                Ok(Range { from: v, to: v })
            }
            fn visit_u64<E: de::Error>(self, v: u64) -> Result<Self::Value, E> {
                Ok(Range {
                    from: v as i64,
                    to: v as i64,
                })
            }
        }
        d.deserialize_any(V)
    }
}

impl Serialize for Range {
    fn serialize<S: Serializer>(&self, s: S) -> Result<S::Ok, S::Error> {
        s.serialize_str(&self.to_string())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_ranges() {
        assert_eq!(Range::parse("50-100").unwrap(), Range::new(50, 100));
        assert_eq!(Range::parse("7").unwrap(), Range::new(7, 7));
        assert!(Range::parse("9-2").is_err());
        assert!(Range::parse("x").is_err());
    }

    #[test]
    fn duration_accepts_go_style() {
        let d: Duration = serde_yaml::from_str("1h30m").unwrap();
        assert_eq!(d.as_std().as_secs(), 5400);
        let z: Duration = serde_yaml::from_str("0").unwrap();
        assert!(z.is_zero());
    }
}
