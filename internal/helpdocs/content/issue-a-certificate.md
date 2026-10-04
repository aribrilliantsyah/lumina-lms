# Issue a certificate

Lumina can issue certificates in four ways: automatically when a learner completes a course, after a one-to-one evaluation, in bulk for everyone in a batch, or by hand from the **Certificates** page. Learners can download their certificates as PDFs and find them on the **Certificates** tab of their profile.

## Completion certificates (courses)

1. Open the course and go to its **Settings** tab.
2. Under **Pricing and certification**, turn on **Completion certificate**.
3. Click **Save**.

When a learner reaches 100% progress, a **Get Certificate** button appears on the course page. Clicking it creates and opens their certificate.

## Evaluated certificates

For a certificate that requires an evaluator to assess the learner first, sell it alongside a free course:

1. In the course's **Settings** tab, turn on **Paid certificate**.
2. Set the **Currency**, **Certificate price**, **Evaluator** and **Timezone**.
3. Click **Save**.

Learners click **Get Certified**, pay, and then book an evaluation slot. Payments need a gateway; see [Setting up a payment gateway](/docs/setting-up-payment-gateway).

### Evaluations in a batch

1. In the batch's **Settings** tab, turn on **Certification** and **Evaluation**, and set an **Evaluation End Date**.
2. Under **Courses**, add each course with its **Evaluator**.

Students then click **Schedule** under **Upcoming Evaluations** and pick one of the **Available Slots**.

### Evaluator availability

Evaluators set their hours on their profile's **Slots** tab: click **Add Slot** and choose a **Day**, **Start Time** and **End Time**. Use **I am unavailable** to block out dates.

### Recording the result

1. The evaluator opens the profile's **Schedule** tab and clicks the evaluation.
2. On the **Evaluation** tab, set a **Rating**, **Status** (Pass or Fail) and **Summary**, then click **Save**.
3. When the status is **Pass**, a **Certification** tab appears. Set the **Issue Date**, an optional **Expiry Date** and the **Template**, and turn on **Published** to make the certificate visible. Click **Save**.

## Bulk certificates for a batch

1. Make sure **Certification** is on in the batch settings.
2. Open the **Batch options** menu in the header and choose **Generate Certificates**.
3. Choose the **Course**, **Evaluator**, **Issue Date**, optional **Expiry Date** and **Template**.
4. Leave **Published** on to list certificates on the certified participants page.
5. Click **Save**.

## Issue a certificate by hand

Moderators, instructors and evaluators see **Certificates** in the sidebar. It lists every certificate with its number, member, course and source.

1. Click **Issue Certificate**.
2. Choose the **Certificate source**:
   - **Generate** builds the PDF from a certificate template each time it is downloaded. Leave **Template** empty for the standard design.
   - **Upload PDF** stores a finished PDF you already have, such as a signed certificate or one from an offline training. Upload it under **Certificate PDF**.
3. Pick the **Member**, then a **Course** or **Batch**. For a certificate that belongs to neither, fill in **Certificate title** instead.
4. Set the **Issue date**, plus an optional **Expiry date**, **Evaluator**, **Grade** and **Remarks**.
5. Enter a **Certificate number**, or leave it empty to have one assigned (`CERT-<year>-00001`, counting up per year). Numbers are unique and may contain letters, digits and `. _ / -`.
6. Leave **Published** on to list the certificate on Certified Members and make its number verifiable.
7. Click **Save**.

Certificates issued from a template still require the member to have completed the course. Uploaded certificates are the evidence themselves, so they can be recorded for anyone.

## Verify a certificate

Anyone can check a certificate at **/verify** (for example `https://your-site/verify?number=CERT-2026-00001`). The page confirms the holder, course, grade and dates of a **published** certificate, and says when it has expired. Unpublished certificates are reported as not found.

## Where certificates appear

- Learners: **View Certificate** on the course page and the **Certificates** tab of their profile.
- Everyone: **Certifications** in the sidebar lists published certificate holders.

To change how certificates look, see [Custom certificate templates](/docs/custom-certificate-templates).
