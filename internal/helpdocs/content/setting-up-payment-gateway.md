# Setting up a payment gateway

Lumina can sell courses, batches and certificates. Payments are processed by **Razorpay** or **Stripe**, both built in. You need Moderator access to Settings.

## Step 1: Get your provider keys

- **Razorpay**: in your Razorpay dashboard, generate an **API Key** (key ID) and **API Secret**.
- **Stripe**: in the Stripe dashboard under Developers → API keys, copy the **Publishable Key** and **Secret Key**.

Use test keys first and switch to live keys when you are ready to take real payments.

## Step 2: Add the gateway

1. Click your name at the bottom of the sidebar and choose **Settings**.
2. Under **Payment**, open **Gateways**.
3. Click **New**.
4. In **Provider**, choose **Razorpay** or **Stripe**.
5. Fill in the credentials:
   - Razorpay: **API Key** and **API Secret**.
   - Stripe: a **Payment Gateway Name**, **Publishable Key** and **Secret Key**.
6. Click **Save**.

The gateway appears in the list. Click it to update its keys later.

## Step 3: Choose the gateway and currency

1. Under **Payment**, open **Configuration**.
2. Set the **Payment Gateway** used for course and batch purchases.
3. Set the **Default Currency**. It is used for course and batch pricing and defaults to USD.
4. Optional settings:
   - **Show USD equivalent amount** and **Apply rounding on equivalent**.
   - **Apply GST for India**, which adds GST for students in India.
   - **Send payment reminders for batch** / **for course**, which email learners who left a payment unfinished.

Changes on this page save automatically.

## Step 4: Set a price

**Paid course**

1. Open the course and go to its **Settings** tab.
2. Under **Pricing and certification**, turn on **Paid course**.
3. Choose the **Currency** and enter the **Course price**.
4. Click **Save**.

**Paid certificate** (free course, paid evaluated certificate): turn on **Paid certificate** instead and set the **Certificate price**. See [Issue a certificate](/docs/issue-a-certificate).

**Paid batch**: in the batch's **Settings** tab, turn on **Paid Batch** and set the **Amount** and **Currency**. See [Create a batch](/docs/create-a-batch).

## How checkout works

Learners click **Buy this course** (for a batch, **Register Now**), fill in their **Billing Details**, optionally apply a **Coupon Code**, and click **Proceed to Payment** to pay on Razorpay or Stripe. After a successful payment they return to Lumina and are enrolled automatically.

## Coupons and transactions

- **Payment → Coupons**: create discount codes learners can apply at checkout.
- **Payment → Transactions**: every payment, with its status.

Enrolment emails and payment reminders need a working mail account. See [Setting up email](/docs/setting-up-email).
