// Shared frontend types.

// The current desktop user has a verified Core display name. Public rows can omit it.
export interface UserProfile {
  uid?: number;
  username?: string;
  level?: number;
  experience?: number;
  rank_score?: number;
  wins_count?: number;
  friend_count?: number;
}
