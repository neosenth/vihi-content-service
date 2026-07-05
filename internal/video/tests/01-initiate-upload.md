# Test: Initiate Upload API

## Test User Credentials
- **User ID:** `1df3efc7-d10b-4fc6-91fc-1791e20a840b`
- **Username:** `satish_kk`
- **Email:** `user@example.com`

---

## API Details
**Service:** `video.v1.VideoService`
**Method:** `InitiateUpload`
**Gateway URL:** `http://localhost:8000`

---

## Request

### Headers
```
Content-Type: application/json
X-User-ID: 1df3efc7-d10b-4fc6-91fc-1791e20a840b
```

### Body
```json
{
  "filename": "test-video.mp4",
  "file_size": 5242880,
  "content_type": "video/mp4",
  "description": "Test video upload - InitiateUpload API test",
  "visibility": "VIDEO_VISIBILITY_PUBLIC",
  "hashtags": ["test", "qa", "demo"],
  "mentions": []
}
```

---

## Expected Response

```json
{
  "videoId": "uuid-format",
  "uploadUrl": "https://132e8c99c8b82c75e31ee2c50721887e.r2.cloudflarestorage.com/certainity/videos/source/...",
  "headers": {
    "Content-Type": "video/mp4"
  },
  "expiresAt": "timestamp",
  "isMultipart": false
}
```

---

## Validations Checklist

- [ ] **videoId** is valid UUID format
- [ ] **uploadUrl** contains R2 domain: `132e8c99c8b82c75e31ee2c50721887e.r2.cloudflarestorage.com`
- [ ] **uploadUrl** contains bucket name: `certainity`
- [ ] **uploadUrl** path starts with `/videos/source/`
- [ ] **expiresAt** is approximately 15 minutes in future
- [ ] **isMultipart** = `false` (for files < 100MB)
- [ ] **headers** contains `Content-Type: video/mp4`
- [ ] Response time < 500ms

---

## Test Scenarios

### Scenario 1: Small Video (< 100MB)
```json
{
  "filename": "small-video.mp4",
  "file_size": 5242880,
  "content_type": "video/mp4"
}
```
**Expected:** `isMultipart = false`, single uploadUrl

### Scenario 2: Large Video (> 100MB)
```json
{
  "filename": "large-video.mp4",
  "file_size": 209715200,
  "content_type": "video/mp4"
}
```
**Expected:** `isMultipart = true`, uploadId and multiple part URLs

### Scenario 3: Invalid File Type
```json
{
  "filename": "document.pdf",
  "file_size": 1048576,
  "content_type": "application/pdf"
}
```
**Expected:** Error - `INVALID_ARGUMENT`

### Scenario 4: File Too Large (> 500MB)
```json
{
  "filename": "huge-video.mp4",
  "file_size": 524288001,
  "content_type": "video/mp4"
}
```
**Expected:** Error - `INVALID_ARGUMENT - file size exceeds maximum`

### Scenario 5: Missing User ID
**Headers:** No `X-User-ID` header
**Expected:** Error - `UNAUTHENTICATED`

---

## What to Save for Next Steps

1. **videoId** - Use in ConfirmUpload (Step 3)
2. **uploadUrl** - Use for R2 upload (Step 2)
3. **expiresAt** - Verify URL expiry time

---

## Testing in Postman

1. Open Postman
2. Create new **gRPC request**
3. Server URL: `localhost:8000`
4. Enable **Use Server Reflection**
5. Select Service: `video.v1.VideoService`
6. Select Method: `InitiateUpload`
7. Add **Metadata** (headers):
   - Key: `X-User-ID`
   - Value: `1df3efc7-d10b-4fc6-91fc-1791e20a840b`
8. Copy request JSON to message body
9. Click **Invoke**
10. Verify response against checklist

---

## cURL Command

```bash
curl -X POST http://localhost:8000/video.v1.VideoService/InitiateUpload \
  -H "Content-Type: application/json" \
  -H "X-User-ID: 1df3efc7-d10b-4fc6-91fc-1791e20a840b" \
  -d '{
    "filename": "test-video.mp4",
    "file_size": 5242880,
    "content_type": "video/mp4",
    "description": "Test video upload",
    "visibility": "VIDEO_VISIBILITY_PUBLIC",
    "hashtags": ["test", "qa"],
    "mentions": []
  }'
```

---

## Expected Logs

### Video Service
```
{"level":"INFO","msg":"InitiateUpload request received","user_id":"1df3efc7-d10b-4fc6-91fc-1791e20a840b"}
{"level":"INFO","msg":"Generated presigned URL","video_id":"...","bucket":"certainity"}
```

### Gateway
```
{"level":"INFO","msg":"Incoming request","service":"video.v1.VideoService","method":"InitiateUpload"}
{"level":"INFO","msg":"Routing to backend","url":"localhost:8002"}
```

---

## Common Issues

### Issue: "unauthenticated" error
**Cause:** Missing or invalid X-User-ID header
**Fix:** Add header with correct user ID

### Issue: "file size exceeds maximum"
**Cause:** file_size > 500MB (MAX_VIDEO_SIZE)
**Fix:** Use smaller file or adjust MAX_VIDEO_SIZE in .env

### Issue: "invalid content type"
**Cause:** Unsupported video format
**Fix:** Use video/mp4, video/quicktime, or video/webm

---

## Next Steps

After successful InitiateUpload:
1. **Step 2:** Upload video to R2 using uploadUrl (PUT request)
2. **Step 3:** Call ConfirmUpload with videoId and ETag
3. **Step 4:** Poll GetVideo until status = VIDEO_STATUS_READY

---

**Status:** ⬜ Not Tested | ✅ Passed | ❌ Failed
**Last Tested:** _____
**Tested By:** _____
